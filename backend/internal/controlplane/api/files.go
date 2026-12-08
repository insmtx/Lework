package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ygpkg/yg-go/logs"
)

const (
	// maxFileReadBytes 是浏览器一次能读取的原始字节数。agent 还会做同样的
	// 上限；这里提前设置，避免前端请求一个超出单帧限制的响应。
	maxFileReadBytes int64 = 512 << 10

	// fileDownloadChunkBytes 是流式下载每次向节点读取的字节数。1 MiB 的
	// 二进制经 JSON 编码最坏约 6 MiB，仍低于 8 MiB 的协议帧上限。
	fileDownloadChunkBytes int64 = 1 << 20

	// maxFileDownloadBytes 拦住误点日志或镜像文件的情况，避免把手机流量
	// 和磁盘打满。
	maxFileDownloadBytes int64 = 100 << 20

	// fileUploadChunkBytes 是每次转给节点的块大小。512 KiB 经 base64 后约
	// 700 KB，留出协议帧与慢速链路的余量。
	fileUploadChunkBytes int64 = 512 << 10

	// maxFileUploadBytes 与下载上限一致，避免一次上传把节点磁盘打满。
	maxFileUploadBytes int64 = 100 << 20
)

// fileWriteParams 与 agentd/handler.FileWriteParams 对应；path 是单段文件名。
type fileWriteParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
	Offset    int64  `json:"offset"`
	Data      string `json:"data"`
}

// fileWriteResult 是节点写文件的结果；path 可能因同名冲突被改写过。
type fileWriteResult struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// windowsAbsPath 让 Windows 盘符路径通过绝对路径校验：控制面跑在 Linux
// 上时 filepath.IsAbs 不认 C:\repo, 但节点本身是 Windows。
var windowsAbsPath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// fileListParams 与 agentd/handler.FileListParams 对应。
type fileListParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
}

// fileReadParams 与 agentd/handler.FileReadParams 对应。
type fileReadParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
	MaxBytes  int64  `json:"max_bytes"`
	Offset    int64  `json:"offset,omitempty"`
}

// fileReadResult 与 agentd/handler.FileReadResult 对应，只保留流式下载用到的
// 字段；content 是 utf-8 文本或 base64。
type fileReadResult struct {
	Encoding  string `json:"encoding"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

// handleFileList 返回节点工作目录下的一级文件列表。
func (a *API) handleFileList(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	directory, path, ok := fileQuery(w, r)
	if !ok {
		return
	}
	if !a.requireNode(w, r, nodeID) {
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "file.list",
		fileListParams{Directory: directory, Path: path})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleFileContent 读取一个文件；路径必须是 workspace 内的相对路径。
func (a *API) handleFileContent(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	directory, path, ok := fileQuery(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(path) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "path is required")
		return
	}
	if !a.requireNode(w, r, nodeID) {
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "file.read",
		fileReadParams{Directory: directory, Path: path, MaxBytes: maxFileReadBytes})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleFileDownload 把节点文件按块读出来，边收边写成 HTTP 响应体。大文件
// 不能一次读完：agent 的响应受 8 MiB 协议帧限制。响应开始后再失败就没法改
// 状态码，只能断开连接让客户端看到下载不完整。
func (a *API) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	directory, path, ok := fileQuery(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(path) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "path is required")
		return
	}
	if !a.requireNode(w, r, nodeID) {
		return
	}

	flusher, _ := w.(http.Flusher)
	var (
		offset      int64
		total       int64
		wroteHeader bool
	)
	for {
		result, err := a.callAgent(r.Context(), nodeID, "file.read", fileReadParams{
			Directory: directory,
			Path:      path,
			MaxBytes:  fileDownloadChunkBytes,
			Offset:    offset,
		})
		if err != nil {
			if !wroteHeader {
				a.writeAgentError(w, err)
				return
			}
			logs.Warnf("controlplane: file download interrupted for node %s path %q at %d: %v",
				nodeID, path, offset, err)
			return
		}

		var chunk fileReadResult
		if err := json.Unmarshal(result, &chunk); err != nil {
			if !wroteHeader {
				writeAPIError(w, http.StatusBadGateway, "agent_error", "agent returned invalid file content")
				return
			}
			logs.Warnf("controlplane: file download decode failed for node %s path %q: %v", nodeID, path, err)
			return
		}

		data, err := chunk.bytes()
		if err != nil {
			if !wroteHeader {
				writeAPIError(w, http.StatusBadGateway, "agent_error", "agent returned invalid file content")
				return
			}
			logs.Warnf("controlplane: file download decode failed for node %s path %q: %v", nodeID, path, err)
			return
		}

		if !wroteHeader {
			if chunk.Size > maxFileDownloadBytes {
				writeAPIError(w, http.StatusRequestEntityTooLarge, "file_too_large",
					fmt.Sprintf("file exceeds %d bytes", maxFileDownloadBytes))
				return
			}
			contentType := downloadContentType(path)
			w.Header().Set("Content-Type", contentType)
			// 工作区文件来自外部仓库，不能让 nosniff 缺失时空内容被嗅探成 HTML。
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if contentType == "image/svg+xml" {
				// SVG 是唯一可能带脚本的内联类型：直接打开时禁脚本与同源访问。
				w.Header().Set("Content-Security-Policy",
					"default-src 'none'; style-src 'unsafe-inline'; sandbox")
			}
			// shortcut: 忽略 Range，音视频能播但不能拖动进度；需要时再按 offset 补 206。
			if chunk.Size > 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(chunk.Size, 10))
			}
			w.WriteHeader(http.StatusOK)
			wroteHeader = true
			total = chunk.Size
		}

		if len(data) == 0 {
			return
		}
		if _, err := w.Write(data); err != nil {
			logs.Warnf("controlplane: file download write failed for node %s path %q: %v", nodeID, path, err)
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		offset += int64(len(data))
		if offset > maxFileDownloadBytes {
			// 节点没报总大小时首块检查拦不住，这里按已写字节数硬停。
			logs.Warnf("controlplane: file download exceeded %d bytes for node %s path %q",
				maxFileDownloadBytes, nodeID, path)
			return
		}
		if !chunk.Truncated {
			return
		}
		if total > 0 && offset >= total {
			return
		}
	}
}

// handleFileUpload 把浏览器 multipart 文件按块转给节点，控制面不在本地
// 落盘，也不把整份文件读进内存。
func (a *API) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	directory := r.URL.Query().Get("directory")
	if directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if !absoluteDirectory(directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}
	if !a.requireNode(w, r, nodeID) {
		return
	}
	// multipart 有边界开销，允许 1 MiB 余量；真正的精确上限在流式读取时检查。
	if r.ContentLength > maxFileUploadBytes+(1<<20) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "file_too_large",
			fmt.Sprintf("file exceeds %d bytes", maxFileUploadBytes))
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "multipart form required")
		return
	}
	var part io.Reader
	finalPath := ""
	for {
		next, nextErr := reader.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid multipart body")
			return
		}
		name := sanitizeUploadName(next.FileName())
		if name == "" {
			_ = next.Close()
			continue
		}
		finalPath = name
		part = next
		break
	}
	if part == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "file part is required")
		return
	}

	buf := make([]byte, fileUploadChunkBytes)
	var offset, total int64
	for {
		n, readErr := io.ReadFull(part, buf)
		if n > 0 {
			total += int64(n)
			if total > maxFileUploadBytes {
				writeAPIError(w, http.StatusRequestEntityTooLarge, "file_too_large",
					fmt.Sprintf("file exceeds %d bytes", maxFileUploadBytes))
				return
			}
			if err := a.writeUploadChunk(w, r, nodeID, directory, finalPath, offset, buf[:n], &finalPath); err != nil {
				return
			}
			offset += int64(n)
		}
		if readErr == io.EOF || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
		if readErr != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "read upload body")
			return
		}
	}
	// 空文件没有 chunk，仍要让节点创建一个空文件。
	if total == 0 {
		if err := a.writeUploadChunk(w, r, nodeID, directory, finalPath, 0, nil, &finalPath); err != nil {
			return
		}
	}
	writeJSON(w, http.StatusOK, fileWriteResult{Path: finalPath, Size: total})
}

// writeUploadChunk sends one chunk and keeps finalPath in sync with the name
// resolved by the agent on the first chunk.
func (a *API) writeUploadChunk(
	w http.ResponseWriter,
	r *http.Request,
	nodeID, directory, path string,
	offset int64,
	data []byte,
	finalPath *string,
) error {
	raw, err := a.callAgent(r.Context(), nodeID, "file.write", fileWriteParams{
		Directory: directory,
		Path:      path,
		Offset:    offset,
		Data:      base64.StdEncoding.EncodeToString(data),
	})
	if err != nil {
		a.writeAgentError(w, err)
		return err
	}
	var result fileWriteResult
	if err := json.Unmarshal(raw, &result); err != nil {
		writeAPIError(w, http.StatusBadGateway, "agent_error", "agent returned invalid file result")
		return err
	}
	if result.Path != "" {
		*finalPath = result.Path
	}
	return nil
}

// sanitizeUploadName reduces a client filename to one path segment. Windows
// separators are normalized first because filepath.Base on Linux treats them
// as ordinary characters.
func sanitizeUploadName(name string) string {
	name = pathpkg.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0) {
		return ""
	}
	return name
}

// bytes 把 utf-8 文本或 base64 内容还原成原始字节。
func (r fileReadResult) bytes() ([]byte, error) {
	if r.Encoding == "base64" {
		return base64.StdEncoding.DecodeString(r.Content)
	}
	return []byte(r.Content), nil
}

// inlineContentTypes 只放允许浏览器内联渲染的类型。工作区文件来自外部
// 仓库，HTML/XML 等可执行内容必须落回下载，否则会变成同源存储型 XSS。
var inlineContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
	".pdf":  "application/pdf",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".m4a":  "audio/mp4",
	".flac": "audio/flac",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",
	".m4v":  "video/x-m4v",
}

// downloadContentType 让浏览器内联渲染图片、PDF 与音视频；其余类型仍用
// octet-stream，保持下载语义。
func downloadContentType(path string) string {
	if contentType, ok := inlineContentTypes[strings.ToLower(filepath.Ext(path))]; ok {
		return contentType
	}
	return "application/octet-stream"
}

// fileQuery validates the shared directory/path query pair.
func fileQuery(w http.ResponseWriter, r *http.Request) (directory, path string, ok bool) {
	query := r.URL.Query()
	directory = query.Get("directory")
	if directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return "", "", false
	}
	if !absoluteDirectory(directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return "", "", false
	}
	return directory, query.Get("path"), true
}

// absoluteDirectory 接受 POSIX 绝对路径和 Windows 盘符/UNC 路径，节点平台
// 由 agent 自己决定，控制面无法在请求时得知。
func absoluteDirectory(path string) bool {
	return filepath.IsAbs(path) || windowsAbsPath.MatchString(path) || strings.HasPrefix(path, `\\`)
}

// requireNode distinguishes an unregistered node (404) from a registered but
// offline node (409). 离线判定与列表接口共用同一个心跳窗口，因此跨实例也
// 不会把连在别处的节点当成不可用。
func (a *API) requireNode(w http.ResponseWriter, r *http.Request, nodeID string) bool {
	if nodeID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "node is required")
		return false
	}
	view, exists, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return false
	}
	if !exists {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return false
	}
	if !view.Connected {
		writeAPIError(w, http.StatusConflict, "node_offline", "node is offline")
		return false
	}
	return true
}
