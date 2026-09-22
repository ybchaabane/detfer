package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"time"
)

type Server struct {
	Version       string
	ProtocolMinor int
	Runner        process.Runner
	Store         *store.FileStore
	Executor      string
}

func (s Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	for {
		var request protocol.Request
		err := protocol.Read(reader, &request)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		response := s.handle(request)
		if err := protocol.Write(out, response); err != nil {
			return err
		}
	}
}

func (s Server) handle(request protocol.Request) protocol.Response {
	response := protocol.Response{ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, RequestID: request.RequestID}
	if request.ProtocolMajor != protocol.Major {
		response.Error = fmt.Sprintf("protocol major mismatch: local=%d remote=%d", protocol.Major, request.ProtocolMajor)
		return response
	}
	switch request.Method {
	case "protocol.handshake":
		return result(response, protocol.Handshake{Version: s.Version, ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, Capabilities: []string{"protocol.handshake", "endpoint.probe", "job.submit", "job.list", "job.get", "job.cancel", "job.retry", "log.read"}})
	case "endpoint.probe":
		return result(response, map[string]any{"ready": true})
	case "job.submit":
		return s.submit(response, request.Params)
	case "job.list":
		return s.list(response)
	case "job.get":
		return s.get(response, request.Params)
	case "job.cancel":
		return s.cancel(response, request.Params)
	case "job.retry":
		return s.retry(response, request.Params)
	case "log.read":
		return s.readLog(response, request.Params)
	default:
		response.Error = fmt.Sprintf("unsupported RPC method %q", request.Method)
		return response
	}
}

func (s Server) submit(response protocol.Response, raw any) protocol.Response {
	data, err := json.Marshal(raw)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	var submit protocol.JobSubmit
	if err := json.Unmarshal(data, &submit); err != nil {
		response.Error = fmt.Sprintf("invalid job.submit params: %v", err)
		return response
	}
	if submit.Spec.Engine != "rsync" || submit.Spec.Source == "" || submit.Spec.Destination == "" || !safeConfigPath(submit.Spec.ManagedConfig) {
		response.Error = "job.submit requires rsync source, destination, and managed_config"
		return response
	}
	if s.Store == nil {
		response.Error = "job store is unavailable"
		return response
	}
	executor := s.Executor
	if executor == "" {
		executor = "remote"
	}
	id, err := store.NewID(executor)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	now := time.Now()
	job := store.Job{ID: id, Executor: executor, Route: submit.Route, Spec: submit.Spec, WorkerVersion: submit.WorkerVersion, State: store.Submitted, CreatedAt: now, UpdatedAt: now}
	if err := s.Store.Create(job); err != nil {
		response.Error = err.Error()
		return response
	}
	if err := s.launch(job); err != nil {
		job.State = store.Failed
		job.Error = err.Error()
		job.UpdatedAt = time.Now()
		_ = s.Store.Save(job)
		response.Error = err.Error()
		return response
	}
	job, _ = s.Store.Get(id)
	return result(response, job)
}

func (s Server) launch(job store.Job) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, "worker", job.ID)
	cmd.Stdin = nil
	stdout, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer stdout.Close()
	cmd.Stdout = stdout
	stderr, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer stderr.Close()
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	current, err := s.Store.Get(job.ID)
	if err != nil {
		return err
	}
	current.PID = cmd.Process.Pid
	current.UpdatedAt = time.Now()
	if err := s.Store.Save(current); err != nil {
		return err
	}
	return s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "worker_started", Message: fmt.Sprintf("pid=%d", job.PID)})
}
func (s Server) list(response protocol.Response) protocol.Response {
	if s.Store == nil {
		return errorResponse(response, "job store is unavailable")
	}
	jobs, err := s.Store.List()
	if err != nil {
		return errorResponse(response, err.Error())
	}
	return result(response, jobs)
}

type jobParam struct {
	JobID string `json:"job_id"`
}

func paramsJobID(params any) (string, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	var p jobParam
	if err := json.Unmarshal(b, &p); err != nil || p.JobID == "" {
		return "", fmt.Errorf("job_id is required")
	}
	return p.JobID, nil
}
func (s Server) get(response protocol.Response, params any) protocol.Response {
	id, err := paramsJobID(params)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	j, err := s.Store.Get(id)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	return result(response, j)
}
func (s Server) cancel(response protocol.Response, params any) protocol.Response {
	id, err := paramsJobID(params)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	j, err := s.Store.Get(id)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	if j.PID > 0 && (j.State == store.Submitted || j.State == store.Authenticating || j.State == store.Running || j.State == store.Verifying) {
		_ = syscall.Kill(-j.PID, syscall.SIGTERM)
	}
	from := j.State
	j.State = store.Cancelled
	j.UpdatedAt = time.Now()
	if err := s.Store.Save(j); err != nil {
		return errorResponse(response, err.Error())
	}
	_ = s.Store.AppendEvent(id, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Cancelled, Message: "cancel requested"})
	return result(response, j)
}
func (s Server) retry(response protocol.Response, params any) protocol.Response {
	id, err := paramsJobID(params)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	j, err := s.Store.Get(id)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	if j.State != store.Failed && j.State != store.AuthRequired && j.State != store.Interrupted {
		return errorResponse(response, "job is not retryable")
	}
	from := j.State
	j.State = store.Submitted
	j.Error = ""
	j.ExitCode = nil
	j.PID = 0
	j.UpdatedAt = time.Now()
	if err := s.Store.Save(j); err != nil {
		return errorResponse(response, err.Error())
	}
	_ = s.Store.AppendEvent(id, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Submitted, Message: "retry requested"})
	if err := s.launch(j); err != nil {
		return errorResponse(response, err.Error())
	}
	j, _ = s.Store.Get(id)
	return result(response, j)
}
func (s Server) readLog(response protocol.Response, params any) protocol.Response {
	b, err := json.Marshal(params)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	var p protocol.LogRead
	if err := json.Unmarshal(b, &p); err != nil || p.JobID == "" {
		return errorResponse(response, "job_id is required")
	}
	data, next, err := s.Store.ReadLog(p.JobID, p.Stream, p.Offset, p.Limit)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	return result(response, protocol.LogChunk{Data: string(data), NextOffset: next, EOF: len(data) == 0})
}
func errorResponse(response protocol.Response, message string) protocol.Response {
	response.Error = message
	return response
}

func safeConfigPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.ContainsAny(path, " \t\r\n;|&$`'\"")
}

func result(response protocol.Response, value any) protocol.Response {
	b, err := json.Marshal(value)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	response.Result = b
	return response
}
