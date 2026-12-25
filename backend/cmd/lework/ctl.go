package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/insmtx/lework/backend/internal/agentd/credential"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
	"github.com/insmtx/lework/backend/internal/ctlclient"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

const (
	cadenceDaily    = "daily"
	cadenceWeekly   = "weekly"
	cadenceInterval = "interval"
)

// ctlOptions 是 `lework ctl` 所有子命令共享的连接参数。
type ctlOptions struct {
	server         string
	credentialPath string
	json           bool
	timeout        time.Duration
	dryRun         bool
}

// exitError 让命令把本地错误固定到稳定退出码；cause 保留给人看的文案。
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("exit %d", e.code)
}

func (e *exitError) Unwrap() error { return e.err }

// exitCode 把错误归类成稳定退出码：0 成功、1 其他、2 用法、3 未认证、4 禁止、5 不存在、6 冲突。
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	switch {
	case ctlclient.IsCode(err, ctlapi.CodeUnauthenticated), ctlclient.IsCode(err, ctlapi.CodeNodeUnclaimed):
		return 3
	case ctlclient.IsCode(err, ctlapi.CodeForbidden):
		return 4
	case ctlclient.IsCode(err, ctlapi.CodeNotFound):
		return 5
	case ctlclient.IsCode(err, ctlapi.CodeConflict), ctlclient.IsCode(err, ctlapi.CodeProjectArchived):
		return 6
	default:
		return 1
	}
}

// errorCode 给 --json 的错误体选一个稳定错误码；未知本地错误按 internal 报。
func errorCode(err error) string {
	var apiErr *ctlclient.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	switch exitCode(err) {
	case 2:
		return ctlapi.CodeInvalidArgument
	case 3:
		return ctlapi.CodeUnauthenticated
	case 4:
		return ctlapi.CodeForbidden
	case 5:
		return ctlapi.CodeNotFound
	case 6:
		return ctlapi.CodeConflict
	default:
		return ctlapi.CodeInternal
	}
}

// ctlEnvelope 是 --json 的输出信封，字段与 ctlapi.Envelope 保持一致。
type ctlEnvelope struct {
	Schema string        `json:"schema"`
	OK     bool          `json:"ok"`
	Data   any           `json:"data,omitempty"`
	Error  *ctlapi.Error `json:"error,omitempty"`
}

func newCtlCommand() *cobra.Command {
	// 客户端版本必须随二进制发布，否则服务端只能看到 ctl/dev。
	ctlclient.Version = version

	o := &ctlOptions{}
	cmd := silenceGroup(&cobra.Command{
		Use:   "ctl",
		Short: "Call the control plane as this node",
		Long: `Call the control plane as the node this binary runs on.

The command authenticates with the node credential written by lework agent, so
it can only touch this node's projects and the owner's schedules. Address and
credential are resolved in this order:

  --server  >  LEWORK_SERVER  >  the address published by lework agent
  --credential  >  the agent's node.credential

Examples:
  lework ctl meta
  lework ctl node
  lework ctl node list
  lework ctl project list
  lework ctl project archive demo
  lework ctl task list
  lework ctl task list --all-nodes --date 2026-12-07
  lework ctl schedule list --project demo
  lework ctl schedule create --project demo --name 巡检 --instruction 检查 --every 2h
  lework ctl schedule run sch_1 --json`,
	})
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return o.report(c, &exitError{code: 2, err: err})
	})

	flags := cmd.PersistentFlags()
	flags.StringVar(&o.server, "server", "", "control plane base URL (defaults to LEWORK_SERVER, then the agent-published address)")
	flags.StringVar(&o.credentialPath, "credential", "", "node credential file (defaults to the agent credential path)")
	flags.BoolVar(&o.json, "json", false, "print a stable JSON envelope")
	flags.DurationVar(&o.timeout, "timeout", 15*time.Second, "request timeout (schedule run defaults to 2m)")
	flags.BoolVar(&o.dryRun, "dry-run", false, "print the request instead of sending it")

	cmd.AddCommand(
		newCtlMetaCommand(o),
		newCtlNodeCommand(o),
		newCtlProjectCommand(o),
		newCtlTaskCommand(o),
		newCtlScheduleCommand(o),
	)
	return cmd
}

// silence makes a leaf command return errors without cobra printing them;
// every leaf routes errors through report so --json stays machine-readable.
func silence(cmd *cobra.Command) *cobra.Command {
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

// silenceGroup only hides usage for commands that just group subcommands, so a
// mistyped subcommand still gets cobra's readable "unknown command" message.
func silenceGroup(cmd *cobra.Command) *cobra.Command {
	cmd.SilenceUsage = true
	return cmd
}

// exactArgs 把参数个数错误也记成用法错误。
func (o *ctlOptions) exactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(n)(cmd, args); err != nil {
			return o.report(cmd, &exitError{code: 2, err: err})
		}
		return nil
	}
}

// exclusiveArgs 在 cobra 的 flag-group 校验之前把互斥冲突变成用法错误；
// 否则 cobra 直接返回普通错误，命令层的稳定退出码与输出格式都会失效。
func (o *ctlOptions) exclusiveArgs(n int, groups ...[]string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		for _, group := range groups {
			var set []string
			for _, name := range group {
				if cmd.Flags().Changed(name) {
					set = append(set, "--"+name)
				}
			}
			if len(set) > 1 {
				return o.report(cmd, &exitError{
					code: 2,
					err:  fmt.Errorf("%s are mutually exclusive", strings.Join(set, ", ")),
				})
			}
		}
		return o.exactArgs(n)(cmd, args)
	}
}

func (o *ctlOptions) report(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	if o.json {
		_ = json.NewEncoder(cmd.OutOrStdout()).Encode(ctlEnvelope{
			Schema: ctlapi.APIVersion,
			OK:     false,
			Error:  &ctlapi.Error{Code: errorCode(err), Message: err.Error()},
		})
	} else {
		fmt.Fprintln(cmd.ErrOrStderr(), err)
	}
	return err
}

func (o *ctlOptions) writeJSON(cmd *cobra.Command, data any) error {
	return json.NewEncoder(cmd.OutOrStdout()).Encode(ctlEnvelope{
		Schema: ctlapi.APIVersion,
		OK:     true,
		Data:   data,
	})
}

// session 解析地址与凭证并构造客户端；dry-run 不经过这里。
func (o *ctlOptions) session(timeout time.Duration) (*ctlclient.Client, error) {
	if timeout <= 0 {
		timeout = o.timeout
	}
	base, err := o.serverURL()
	if err != nil {
		return nil, err
	}
	secret, err := o.credentialValue()
	if err != nil {
		return nil, err
	}
	return ctlclient.New(base, secret, ctlclient.WithHTTPClient(&http.Client{Timeout: timeout})), nil
}

func (o *ctlOptions) serverURL() (string, error) {
	if s := strings.TrimSpace(o.server); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(os.Getenv("LEWORK_SERVER")); s != "" {
		return s, nil
	}
	url, err := servicefile.ReadControlPlane()
	if err == nil {
		return url, nil
	}
	code := 1
	if errors.Is(err, fs.ErrNotExist) {
		code = 2
	}
	return "", &exitError{code: code, err: fmt.Errorf("control plane address not found: %w; start `lework agent` or pass --server", err)}
}

func (o *ctlOptions) credentialValue() (string, error) {
	if path := strings.TrimSpace(o.credentialPath); path != "" {
		return loadCredential(path)
	}
	candidates := credentialCandidates()
	for _, path := range candidates {
		raw, ok, err := credential.Load(path)
		if err != nil {
			return "", err
		}
		if ok {
			return raw, nil
		}
	}
	return "", &exitError{
		code: 3,
		err: fmt.Errorf("no node credential at %s; run `lework ctl` as the same OS user as `lework agent`, or pass --credential",
			strings.Join(candidates, ", ")),
	}
}

func loadCredential(path string) (string, error) {
	raw, ok, err := credential.Load(path)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", &exitError{code: 3, err: fmt.Errorf("no node credential at %s; run `lework agent` to pair this node", path)}
	}
	return raw, nil
}

// credentialCandidates lists where a same-user `lework ctl` may find the node
// credential: the combined-mode platform path first, then the standalone
// agent's default next to agent.yaml (e.g. /etc/lework/node.credential).
func credentialCandidates() []string {
	paths := []string{credential.DefaultPath("")}
	agentPath := credential.DefaultPath(defaultConfigPath())
	if agentPath != paths[0] {
		paths = append(paths, agentPath)
	}
	return paths
}

// printDryRun 只格式化请求，不创建客户端也不发请求。
func (o *ctlOptions) printDryRun(cmd *cobra.Command, method, path string, body any) error {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s %s\n", method, path)
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode dry-run body: %w", err)
		}
		fmt.Fprintln(out, string(raw))
	}
	return nil
}

func ensureMeta(ctx context.Context, client *ctlclient.Client, required ...string) error {
	if len(required) == 0 {
		required = []string{ctlapi.FeatureSchedules, ctlapi.FeatureProjects, ctlapi.FeatureRun}
	}
	meta, err := client.Meta(ctx)
	if err != nil {
		return err
	}
	var missing []string
	for _, feature := range required {
		if !slices.Contains(meta.Features, feature) {
			missing = append(missing, feature)
		}
	}
	if len(missing) > 0 {
		return &ctlclient.APIError{
			Code:    ctlapi.CodeUnsupported,
			Message: "server lacks required features: " + strings.Join(missing, ", "),
		}
	}
	return nil
}

func newCtlMetaCommand(o *ctlOptions) *cobra.Command {
	return silence(&cobra.Command{
		Use:   "meta",
		Short: "Show API version, node identity and features",
		Args:  o.exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlMeta(cmd, o))
		},
	})
}

func runCtlMeta(cmd *cobra.Command, o *ctlOptions) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, "/api/ctl/v1/meta", nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	meta, err := client.Meta(cmd.Context())
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, meta)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "节点: %s\n", orDash(meta.NodeID))
	fmt.Fprintf(out, "owner: %s\n", orDash(meta.Owner))
	fmt.Fprintf(out, "服务端版本: %s\n", orDash(meta.ServerVersion))
	fmt.Fprintf(out, "能力: %s\n", orDash(strings.Join(meta.Features, ", ")))
	return nil
}

func newCtlNodeCommand(o *ctlOptions) *cobra.Command {
	cmd := silence(&cobra.Command{
		Use:   "node",
		Short: "Show this node or list nodes owned by this owner",
		Args:  o.exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlNode(cmd, o))
		},
	})
	cmd.AddCommand(newCtlNodeListCommand(o))
	return cmd
}

func newCtlNodeListCommand(o *ctlOptions) *cobra.Command {
	return silence(&cobra.Command{
		Use:   "list",
		Short: "List all nodes owned by this owner",
		Args:  o.exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlNodeList(cmd, o))
		},
	})
}

func runCtlNodeList(cmd *cobra.Command, o *ctlOptions) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, "/api/ctl/v1/nodes", nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client, ctlapi.FeatureNodes); err != nil {
		return err
	}
	nodes, err := client.Nodes(cmd.Context())
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, nodes)
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\t名称\t系统\tAgent\t状态\t最后心跳")
	for _, node := range nodes {
		lastSeen := "-"
		if !node.LastSeen.IsZero() {
			lastSeen = node.LastSeen.Local().Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s/%s\t%s\t%s\t%s\n",
			node.ID, node.Name, orDash(node.OS), orDash(node.Arch), orDash(node.AgentVersion),
			map[bool]string{true: "在线", false: "离线"}[node.Connected], lastSeen)
	}
	return tw.Flush()
}

func runCtlNode(cmd *cobra.Command, o *ctlOptions) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, "/api/ctl/v1/node", nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	node, err := client.Node(cmd.Context())
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, node)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "ID: %s\n", orDash(node.ID))
	fmt.Fprintf(out, "名称: %s\n", orDash(node.Name))
	fmt.Fprintf(out, "系统: %s/%s\n", orDash(node.OS), orDash(node.Arch))
	fmt.Fprintf(out, "Agent: %s\n", orDash(node.AgentVersion))
	fmt.Fprintf(out, "状态: %s\n", map[bool]string{true: "在线", false: "离线"}[node.Connected])
	fmt.Fprintf(out, "最后心跳: %s\n", node.LastSeen.Local().Format("2006-01-02 15:04:05"))
	return nil
}

func newCtlProjectCommand(o *ctlOptions) *cobra.Command {
	cmd := silenceGroup(&cobra.Command{
		Use:   "project",
		Short: "Inspect projects on this node",
	})
	cmd.AddCommand(
		silence(&cobra.Command{
			Use:   "list",
			Short: "List projects on this node",
			Args:  o.exactArgs(0),
			RunE: func(cmd *cobra.Command, _ []string) error {
				return o.report(cmd, runCtlProjectList(cmd, o))
			},
		}),
		silence(&cobra.Command{
			Use:   "archive KEY",
			Short: "Archive a project on this node",
			Args:  o.exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return o.report(cmd, runCtlProjectArchive(cmd, o, args[0], true))
			},
		}),
		silence(&cobra.Command{
			Use:   "unarchive KEY",
			Short: "Unarchive a project on this node",
			Args:  o.exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return o.report(cmd, runCtlProjectArchive(cmd, o, args[0], false))
			},
		}),
	)
	return cmd
}

func runCtlProjectArchive(cmd *cobra.Command, o *ctlOptions, key string, archived bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return &exitError{code: 2, err: errors.New("project key is required")}
	}
	path := "/api/ctl/v1/projects/" + url.PathEscape(key) + "/archived"
	in := ctlapi.ProjectArchiveInput{Archived: archived}
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodPut, path, in)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client, ctlapi.FeatureProjectArchive); err != nil {
		return err
	}
	if err := client.SetProjectArchived(cmd.Context(), key, archived); err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, map[string]any{"key": key, "archived": archived})
	}
	action := "已归档项目"
	if !archived {
		action = "已取消归档项目"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", action, key)
	return nil
}

func runCtlProjectList(cmd *cobra.Command, o *ctlOptions) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, "/api/ctl/v1/projects", nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	projects, err := client.Projects(cmd.Context())
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, projects)
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "KEY\t路径\tVCS\t归档")
	for _, project := range projects {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", project.Key, project.Path, orDash(project.VCS),
			map[bool]string{true: "是", false: "-"}[project.Archived])
	}
	return tw.Flush()
}

func newCtlTaskCommand(o *ctlOptions) *cobra.Command {
	cmd := silenceGroup(&cobra.Command{
		Use:   "task",
		Short: "List tasks (OpenCode sessions) that ran on this node",
	})
	cmd.AddCommand(newCtlTaskListCommand(o))
	return cmd
}

func newCtlTaskListCommand(o *ctlOptions) *cobra.Command {
	var date, project string
	var allNodes bool
	cmd := silence(&cobra.Command{
		Use:   "list",
		Short: "List tasks with activity on a day (default today)",
		Long: `List the OpenCode/Codex sessions that had activity on one local day.

Days are interpreted in the timezone of the machine running this command; the
control plane only receives an absolute window (since inclusive, until exclusive).
A task is included when its last update falls inside the window, so sessions
started yesterday and continued today also show up.

With --all-nodes, tasks from all nodes owned by this owner are merged and each
task carries node_id. Offline nodes are skipped when other nodes answer.`,
		Args: o.exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlTaskList(cmd, o, date, project, allNodes))
		},
	})
	cmd.Flags().StringVar(&date, "date", "", "day in YYYY-MM-DD (default today, local timezone)")
	cmd.Flags().StringVar(&project, "project", "", "only tasks for this project key")
	cmd.Flags().BoolVar(&allNodes, "all-nodes", false, "aggregate tasks from all nodes owned by this owner")
	return cmd
}

func runCtlTaskList(cmd *cobra.Command, o *ctlOptions, date, project string, allNodes bool) error {
	now := time.Now()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	if date != "" {
		parsed, err := time.ParseInLocation("2006-01-02", date, time.Local)
		if err != nil {
			return &exitError{code: 2, err: fmt.Errorf("--date must be YYYY-MM-DD: %w", err)}
		}
		since = parsed
	}
	until := since.AddDate(0, 0, 1)

	query := url.Values{}
	query.Set("since", since.Format(time.RFC3339))
	query.Set("until", until.Format(time.RFC3339))
	if project != "" {
		query.Set("project", project)
	}
	if allNodes {
		query.Set("all_nodes", "true")
	}
	path := "/api/ctl/v1/tasks?" + query.Encode()
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, path, nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	required := []string{ctlapi.FeatureTasks}
	if allNodes {
		required = append(required, ctlapi.FeatureNodes)
	}
	if err := ensureMeta(cmd.Context(), client, required...); err != nil {
		return err
	}
	tasks, err := client.ListTasks(cmd.Context(), since, until, project, allNodes)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, tasks)
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if allNodes {
		fmt.Fprintln(tw, "节点\t时间\t项目\t状态\t标题")
	} else {
		fmt.Fprintln(tw, "时间\t项目\t状态\t标题")
	}
	for _, task := range tasks {
		title := task.Title
		if !task.CreatedAt.IsZero() && !task.CreatedAt.Before(since) && task.CreatedAt.Before(until) {
			title = "新 " + title
		}
		outcome := task.Outcome
		if outcome == "" {
			outcome = "-"
		}
		if allNodes {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				orDash(task.NodeID), task.UpdatedAt.Local().Format("15:04"), task.ProjectKey, outcome, title)
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
				task.UpdatedAt.Local().Format("15:04"), task.ProjectKey, outcome, title)
		}
	}
	return tw.Flush()
}

func newCtlScheduleCommand(o *ctlOptions) *cobra.Command {
	cmd := silenceGroup(&cobra.Command{
		Use:   "schedule",
		Short: "Manage schedules for this node",
	})
	cmd.AddCommand(
		newCtlScheduleListCommand(o),
		newCtlScheduleGetCommand(o),
		newCtlScheduleCreateCommand(o),
		newCtlScheduleUpdateCommand(o),
		newCtlScheduleDeleteCommand(o),
		newCtlScheduleRunCommand(o),
		newCtlScheduleRunsCommand(o),
		newCtlScheduleOutputCommand(o),
	)
	return cmd
}

func newCtlScheduleListCommand(o *ctlOptions) *cobra.Command {
	var project string
	cmd := silence(&cobra.Command{
		Use:   "list",
		Short: "List schedules",
		Args:  o.exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlScheduleList(cmd, o, project))
		},
	})
	cmd.Flags().StringVar(&project, "project", "", "only schedules for this project key")
	return cmd
}

func runCtlScheduleList(cmd *cobra.Command, o *ctlOptions, project string) error {
	path := "/api/ctl/v1/schedules"
	if project != "" {
		path += "?" + url.Values{"project": {project}}.Encode()
	}
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, path, nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	schedules, err := client.ListSchedules(cmd.Context(), project)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, schedules)
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\t名称\t频率\t下次\t状态")
	for _, schedule := range schedules {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			schedule.ID, schedule.Name, describeCadence(schedule), describeNext(schedule), describeEnabled(schedule))
	}
	return tw.Flush()
}

func newCtlScheduleGetCommand(o *ctlOptions) *cobra.Command {
	return silence(&cobra.Command{
		Use:   "get ID",
		Short: "Show one schedule",
		Args:  o.exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleGet(cmd, o, args[0]))
		},
	})
}

func runCtlScheduleGet(cmd *cobra.Command, o *ctlOptions, id string) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, schedulePath(id), nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	schedule, err := client.GetSchedule(cmd.Context(), id)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, schedule)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "ID: %s\n", schedule.ID)
	fmt.Fprintf(out, "名称: %s\n", schedule.Name)
	fmt.Fprintf(out, "项目: %s\n", schedule.ProjectKey)
	fmt.Fprintf(out, "指令: %s\n", schedule.Instruction)
	fmt.Fprintf(out, "频率: %s\n", describeCadence(schedule))
	fmt.Fprintf(out, "时区: %s\n", schedule.Timezone)
	fmt.Fprintf(out, "下次: %s\n", describeNext(schedule))
	fmt.Fprintf(out, "状态: %s\n", describeEnabled(schedule))
	return nil
}

func newCtlScheduleCreateCommand(o *ctlOptions) *cobra.Command {
	var project, name, instruction, notify, keyword string
	cadence := &ctlCadence{}
	cmd := silence(&cobra.Command{
		Use:   "create",
		Short: "Create a schedule",
		Long: `Create a schedule. Exactly one cadence is required:
  --every 2h              repeat every N minutes/hours/days (5m..7d)
  --daily 21:00           every day at HH:MM
  --weekly "mon,wed 09:00" every listed day at HH:MM`,
		Args: o.exclusiveArgs(0, []string{"every", "daily", "weekly"}),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.report(cmd, runCtlScheduleCreate(cmd, o, ctlCreateFlags{
				project: project, name: name, instruction: instruction,
				notify: notify, keyword: keyword, cadence: *cadence,
			}))
		},
	})
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "project key (required)")
	f.StringVar(&name, "name", "", "schedule name (required)")
	f.StringVar(&instruction, "instruction", "", "instruction sent to OpenCode (required)")
	f.StringVar(&notify, "notify", "", "notify mode: always or keyword")
	f.StringVar(&keyword, "keyword", "", "notify keyword when --notify keyword")
	addCtlCadenceFlags(cmd, cadence)
	return cmd
}

type ctlCreateFlags struct {
	project, name, instruction, notify, keyword string
	cadence                                     ctlCadence
}

func runCtlScheduleCreate(cmd *cobra.Command, o *ctlOptions, f ctlCreateFlags) error {
	if strings.TrimSpace(f.project) == "" {
		return &exitError{code: 2, err: errors.New("--project is required")}
	}
	if strings.TrimSpace(f.name) == "" {
		return &exitError{code: 2, err: errors.New("--name is required")}
	}
	if strings.TrimSpace(f.instruction) == "" {
		return &exitError{code: 2, err: errors.New("--instruction is required")}
	}
	in := ctlapi.ScheduleInput{
		ProjectKey:    strings.TrimSpace(f.project),
		Name:          f.name,
		Instruction:   f.instruction,
		NotifyMode:    f.notify,
		NotifyKeyword: f.keyword,
	}
	if err := f.cadence.applyCreate(&in); err != nil {
		return &exitError{code: 2, err: err}
	}
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodPost, "/api/ctl/v1/schedules", in)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	schedule, err := client.CreateSchedule(cmd.Context(), in)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, schedule)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "已创建计划 %s（%s，%s）\n", schedule.ID, schedule.Name, describeCadence(schedule))
	return nil
}

type ctlUpdateFlags struct {
	name, instruction, notify, keyword string
	enable, disable                    bool
	cadence                            ctlCadence
}

func newCtlScheduleUpdateCommand(o *ctlOptions) *cobra.Command {
	var f ctlUpdateFlags
	cmd := silence(&cobra.Command{
		Use:   "update ID",
		Short: "Update a schedule",
		Args:  o.exclusiveArgs(1, []string{"every", "daily", "weekly"}, []string{"enable", "disable"}),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleUpdate(cmd, o, args[0], f))
		},
	})
	flags := cmd.Flags()
	flags.StringVar(&f.name, "name", "", "new name")
	flags.StringVar(&f.instruction, "instruction", "", "new instruction")
	flags.StringVar(&f.notify, "notify", "", "notify mode: always or keyword")
	flags.StringVar(&f.keyword, "keyword", "", "notify keyword when --notify keyword")
	flags.BoolVar(&f.enable, "enable", false, "enable the schedule")
	flags.BoolVar(&f.disable, "disable", false, "disable the schedule")
	cmd.MarkFlagsMutuallyExclusive("enable", "disable")
	addCtlCadenceFlags(cmd, &f.cadence)
	return cmd
}

func runCtlScheduleUpdate(cmd *cobra.Command, o *ctlOptions, id string, f ctlUpdateFlags) error {
	var patch ctlapi.SchedulePatch
	changed := false
	if cmd.Flags().Changed("name") {
		patch.Name = &f.name
		changed = true
	}
	if cmd.Flags().Changed("instruction") {
		patch.Instruction = &f.instruction
		changed = true
	}
	if cmd.Flags().Changed("notify") {
		patch.NotifyMode = &f.notify
		changed = true
	}
	if cmd.Flags().Changed("keyword") {
		patch.NotifyKeyword = &f.keyword
		changed = true
	}
	if f.enable || f.disable {
		enabled := f.enable
		patch.Enabled = &enabled
		changed = true
	}
	cadenceChanged, err := f.cadence.applyPatch(&patch)
	if err != nil {
		return &exitError{code: 2, err: err}
	}
	changed = changed || cadenceChanged
	if !changed {
		return &exitError{code: 2, err: errors.New("nothing to update; pass at least one flag")}
	}
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodPatch, schedulePath(id), patch)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	schedule, err := client.UpdateSchedule(cmd.Context(), id, patch)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, schedule)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "已更新计划 %s（%s，%s）\n", schedule.ID, schedule.Name, describeCadence(schedule))
	return nil
}

func newCtlScheduleDeleteCommand(o *ctlOptions) *cobra.Command {
	return silence(&cobra.Command{
		Use:   "delete ID",
		Short: "Delete a schedule",
		Args:  o.exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleDelete(cmd, o, args[0]))
		},
	})
}

func runCtlScheduleDelete(cmd *cobra.Command, o *ctlOptions, id string) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodDelete, schedulePath(id), nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	if err := client.DeleteSchedule(cmd.Context(), id); err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, map[string]string{"id": id})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "已删除计划 %s\n", id)
	return nil
}

func newCtlScheduleRunCommand(o *ctlOptions) *cobra.Command {
	return silence(&cobra.Command{
		Use:   "run ID",
		Short: "Run a schedule once now",
		Args:  o.exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleRun(cmd, o, args[0]))
		},
	})
}

func runCtlScheduleRun(cmd *cobra.Command, o *ctlOptions, id string) error {
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodPost, schedulePath(id)+"/run", nil)
	}
	timeout := time.Duration(0)
	if !cmd.Flags().Changed("timeout") {
		timeout = 2 * time.Minute
	}
	client, err := o.session(timeout)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client); err != nil {
		return err
	}
	run, err := client.RunSchedule(cmd.Context(), id)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, run)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "已触发计划 %s: %s\n", id, orDash(run.Status))
	return nil
}

func newCtlScheduleRunsCommand(o *ctlOptions) *cobra.Command {
	var limit int
	cmd := silence(&cobra.Command{
		Use:   "runs ID",
		Short: "List recent runs of a schedule",
		Args:  o.exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleRuns(cmd, o, args[0], limit))
		},
	})
	cmd.Flags().IntVar(&limit, "limit", 10, "how many runs to show (1..100)")
	return cmd
}

// runCtlScheduleRuns 输出触发历史，用来回答「昨天跑没跑、为什么没跑」。
func runCtlScheduleRuns(cmd *cobra.Command, o *ctlOptions, id string, limit int) error {
	if limit < 1 || limit > 100 {
		return &exitError{code: 2, err: errors.New("--limit must be between 1 and 100")}
	}
	path := schedulePath(id) + "/runs?" + url.Values{"limit": {strconv.Itoa(limit)}}.Encode()
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, path, nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client, ctlapi.FeatureRuns); err != nil {
		return err
	}
	runs, err := client.ListScheduleRuns(cmd.Context(), id, limit)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, runs)
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\t时间\t触发\t状态\t会话\t错误")
	for _, run := range runs {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
			run.ID, run.At.Local().Format("2006-01-02 15:04"), describeTrigger(run.Trigger),
			run.Status, orDash(run.SessionID), run.Error)
	}
	return tw.Flush()
}

func newCtlScheduleOutputCommand(o *ctlOptions) *cobra.Command {
	var runID uint64
	cmd := silence(&cobra.Command{
		Use:   "output ID",
		Short: "Print the last assistant reply of a schedule run",
		Long: `Print the last assistant reply of the session a schedule run used.

Defaults to the latest run; use --run to pick an older run's session.

The reply is the session's newest assistant message, not a snapshot taken at
run time: schedules reuse their session, so an older run shows the same
session's latest reply. Plain output is the reply text only, so it can be
piped or redirected.`,
		Args: o.exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.report(cmd, runCtlScheduleOutput(cmd, o, args[0], uint(runID)))
		},
	})
	cmd.Flags().Uint64Var(&runID, "run", 0, "use the session of this run id instead of the latest run")
	return cmd
}

// runCtlScheduleOutput 打印运行会话的最终回复；回复为空表示该轮可能仍在执行。
func runCtlScheduleOutput(cmd *cobra.Command, o *ctlOptions, id string, runID uint) error {
	path := schedulePath(id) + "/output"
	if runID > 0 {
		path += "?" + url.Values{"run": {strconv.FormatUint(uint64(runID), 10)}}.Encode()
	}
	if o.dryRun {
		return o.printDryRun(cmd, http.MethodGet, path, nil)
	}
	client, err := o.session(0)
	if err != nil {
		return err
	}
	if err := ensureMeta(cmd.Context(), client, ctlapi.FeatureOutput); err != nil {
		return err
	}
	out, err := client.ScheduleOutput(cmd.Context(), id, runID)
	if err != nil {
		return err
	}
	if o.json {
		return o.writeJSON(cmd, out)
	}
	// 运行信息走 stderr，stdout 只留正文，方便重定向成日报文件。
	fmt.Fprintf(cmd.ErrOrStderr(), "运行 %d · %s · %s\n", out.RunID, out.Status, out.At.Local().Format("2006-01-02 15:04"))
	if strings.TrimSpace(out.Reply) == "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "（这次运行还没有回复，可能仍在执行）")
		return nil
	}
	fmt.Fprintln(cmd.OutOrStdout(), strings.TrimRight(out.Reply, "\n"))
	return nil
}

func describeTrigger(trigger string) string {
	switch trigger {
	case "scheduled":
		return "定时"
	case "manual":
		return "手动"
	default:
		return orDash(trigger)
	}
}

func schedulePath(id string) string {
	return "/api/ctl/v1/schedules/" + url.PathEscape(id)
}

// ctlCadence 承载三种互斥的频率参数。
type ctlCadence struct {
	every    string
	daily    string
	weekly   string
	timezone string
}

func addCtlCadenceFlags(cmd *cobra.Command, c *ctlCadence) {
	f := cmd.Flags()
	f.StringVar(&c.every, "every", "", "repeat every N with unit m, h or d (5m..7d), e.g. 90m, 2h, 1d")
	f.StringVar(&c.daily, "daily", "", "run every day at HH:MM")
	f.StringVar(&c.weekly, "weekly", "", `run weekly at "days HH:MM", e.g. "mon,wed 09:00"`)
	f.StringVar(&c.timezone, "timezone", "", "IANA timezone (defaults to the server)")
	cmd.MarkFlagsMutuallyExclusive("every", "daily", "weekly")
}

func (c *ctlCadence) applyCreate(in *ctlapi.ScheduleInput) error {
	in.Timezone = c.timezone
	switch {
	case c.every != "":
		minutes, err := parseEveryMinutes(c.every)
		if err != nil {
			return err
		}
		in.Cadence = cadenceInterval
		in.IntervalMinutes = minutes
	case c.daily != "":
		hour, minute, err := parseClock(c.daily)
		if err != nil {
			return err
		}
		in.Cadence = cadenceDaily
		in.Hour = hour
		in.Minute = minute
	case c.weekly != "":
		days, hour, minute, err := parseWeekly(c.weekly)
		if err != nil {
			return err
		}
		in.Cadence = cadenceWeekly
		in.DaysOfWeek = days
		in.Hour = hour
		in.Minute = minute
	default:
		return errors.New("one of --every, --daily or --weekly is required")
	}
	return nil
}

// applyPatch 只在显式传入频率时改字段；切到 interval 必须同时清零 hour、
// minute 与 days_of_week，否则服务端会拒绝混合字段。
func (c *ctlCadence) applyPatch(patch *ctlapi.SchedulePatch) (bool, error) {
	changed := false
	if c.timezone != "" {
		patch.Timezone = &c.timezone
		changed = true
	}
	switch {
	case c.every != "":
		minutes, err := parseEveryMinutes(c.every)
		if err != nil {
			return false, err
		}
		cadence := cadenceInterval
		zero := 0
		empty := []int{}
		patch.Cadence = &cadence
		patch.IntervalMinutes = &minutes
		patch.Hour = &zero
		patch.Minute = &zero
		patch.DaysOfWeek = &empty
		return true, nil
	case c.daily != "":
		hour, minute, err := parseClock(c.daily)
		if err != nil {
			return false, err
		}
		cadence := cadenceDaily
		patch.Cadence = &cadence
		patch.Hour = &hour
		patch.Minute = &minute
		return true, nil
	case c.weekly != "":
		days, hour, minute, err := parseWeekly(c.weekly)
		if err != nil {
			return false, err
		}
		cadence := cadenceWeekly
		patch.Cadence = &cadence
		patch.DaysOfWeek = &days
		patch.Hour = &hour
		patch.Minute = &minute
		return true, nil
	}
	return changed, nil
}

func parseEveryMinutes(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) < 2 {
		return 0, fmt.Errorf("--every %q: want an integer followed by m, h or d", raw)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("--every %q: want an integer followed by m, h or d", raw)
	}
	var minutes int
	switch s[len(s)-1] {
	case 'm':
		minutes = n
	case 'h':
		minutes = n * 60
	case 'd':
		minutes = n * 24 * 60
	default:
		return 0, fmt.Errorf("--every %q: unit must be m, h or d", raw)
	}
	if minutes < 5 {
		return 0, fmt.Errorf("--every %q: minimum is 5m", raw)
	}
	if minutes > 10080 {
		return 0, fmt.Errorf("--every %q: maximum is 7d", raw)
	}
	return minutes, nil
}

func parseClock(raw string) (int, int, error) {
	parts := strings.SplitN(strings.TrimSpace(raw), ":", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("--daily/--weekly time %q: want HH:MM", raw)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("time %q: hour must be 00..23", raw)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("time %q: minute must be 00..59", raw)
	}
	return hour, minute, nil
}

func parseWeekly(raw string) ([]int, int, int, error) {
	fields := strings.Fields(raw)
	if len(fields) != 2 {
		return nil, 0, 0, fmt.Errorf(`--weekly %q: want "days HH:MM", e.g. "mon,wed 09:00"`, raw)
	}
	days, err := parseDays(fields[0])
	if err != nil {
		return nil, 0, 0, err
	}
	hour, minute, err := parseClock(fields[1])
	if err != nil {
		return nil, 0, 0, err
	}
	return days, hour, minute, nil
}

var ctlWeekdayNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

func parseDays(raw string) ([]int, error) {
	days := []int{}
	for _, part := range strings.Split(raw, ",") {
		day, ok := ctlWeekdayNames[strings.ToLower(strings.TrimSpace(part))]
		if !ok {
			return nil, fmt.Errorf("unknown day %q (use sun,mon,tue,wed,thu,fri,sat)", part)
		}
		if !slices.Contains(days, day) {
			days = append(days, day)
		}
	}
	if len(days) == 0 {
		return nil, errors.New("--weekly: at least one day is required")
	}
	slices.Sort(days)
	return days, nil
}

func describeCadence(s ctlapi.Schedule) string {
	switch s.Cadence {
	case cadenceInterval:
		return fmt.Sprintf("每 %d 分钟", s.IntervalMinutes)
	case cadenceDaily:
		return fmt.Sprintf("每天 %02d:%02d", s.Hour, s.Minute)
	case cadenceWeekly:
		return fmt.Sprintf("每周 %s %02d:%02d", weekdayList(s.DaysOfWeek), s.Hour, s.Minute)
	default:
		return orDash(s.Cadence)
	}
}

func weekdayList(days []int) string {
	if len(days) == 0 {
		return "-"
	}
	names := make([]string, 0, len(days))
	for _, day := range days {
		for name, value := range ctlWeekdayNames {
			if value == day {
				names = append(names, name)
				break
			}
		}
	}
	return strings.Join(names, ",")
}

func describeNext(s ctlapi.Schedule) string {
	if s.NextRunAt == nil {
		return "-"
	}
	return s.NextRunAt.Local().Format("2006-01-02 15:04")
}

func describeEnabled(s ctlapi.Schedule) string {
	if s.Enabled {
		return "启用"
	}
	return "停用"
}

func orDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
