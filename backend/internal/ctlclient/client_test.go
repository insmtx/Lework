package ctlclient_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/ctlclient"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

func TestClientMapsErrorEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"nope"}}`))
	}))
	defer srv.Close()

	_, err := ctlclient.New(srv.URL, "secret").ListSchedules(context.Background(), "")
	if err == nil || !ctlclient.IsCode(err, ctlapi.CodeForbidden) {
		t.Fatalf("err = %v", err)
	}
}

func TestClientRejectsMissingMetaVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"node_id":"n1"}}`))
	}))
	defer srv.Close()

	if _, err := ctlclient.New(srv.URL, "secret").Meta(context.Background()); err == nil {
		t.Fatal("missing api_version must fail")
	}
}

func TestClientIgnoresUnknownFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"sch_1","name":"x","future_field":1}]}`))
	}))
	defer srv.Close()

	list, err := ctlclient.New(srv.URL, "secret").ListSchedules(context.Background(), "")
	if err != nil || len(list) != 1 || list[0].ID != "sch_1" {
		t.Fatalf("list = %v, %v", list, err)
	}
}

func TestClientNormalizesUnknownErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"schema":"v1","ok":false,"error":{"code":"brand_new","message":"boom"}}`))
	}))
	defer srv.Close()

	_, err := ctlclient.New(srv.URL, "secret").ListSchedules(context.Background(), "")
	var apiErr *ctlclient.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != ctlapi.CodeInternal || apiErr.Message != "boom" {
		t.Fatalf("err = %+v", err)
	}
}

func TestClientNormalizesWSToHTTPAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("X-Lework-Client"); got != "ctl/"+ctlclient.Version+" "+runtime.GOOS+"/"+runtime.GOARCH {
			t.Errorf("client header = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":{"api_version":"v1"}}`))
	}))
	defer srv.Close()

	base := strings.Replace(srv.URL, "http://", "ws://", 1) + "/"
	if _, err := ctlclient.New(base, "secret").Meta(context.Background()); err != nil {
		t.Fatalf("meta: %v", err)
	}
}

func TestClientRoutesWriteMethods(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	c := ctlclient.New(srv.URL, "secret")
	ctx := context.Background()
	_, _ = c.CreateSchedule(ctx, ctlapi.ScheduleInput{Name: "n"})
	_, _ = c.UpdateSchedule(ctx, "sch_1", ctlapi.SchedulePatch{})
	_ = c.DeleteSchedule(ctx, "sch_1")
	_, _ = c.RunSchedule(ctx, "sch_1")
	_ = c.SetProjectArchived(ctx, "p1", true)

	want := []string{
		"POST /api/ctl/v1/schedules",
		"PATCH /api/ctl/v1/schedules/sch_1",
		"DELETE /api/ctl/v1/schedules/sch_1",
		"POST /api/ctl/v1/schedules/sch_1/run",
		"PUT /api/ctl/v1/projects/p1/archived",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}

func TestClientListTasksBuildsTimeWindow(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{"data":[{"id":"ses_1","title":"日报","outcome":"succeeded"}]}`))
	}))
	defer srv.Close()

	since := time.Date(2026, 12, 7, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	until := since.Add(24 * time.Hour)
	c := ctlclient.New(srv.URL, "secret")
	tasks, err := c.ListTasks(context.Background(), since, until, "p1", true)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if gotPath != "/api/ctl/v1/tasks" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.Contains(gotQuery, "project=p1") || !strings.Contains(gotQuery, "since=") ||
		!strings.Contains(gotQuery, "until=") || !strings.Contains(gotQuery, "all_nodes=true") {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(tasks) != 1 || tasks[0].Title != "日报" {
		t.Fatalf("tasks = %+v", tasks)
	}
}
