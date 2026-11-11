package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"remote-xfer/internal/engine/rsync"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"remote-xfer/internal/worker"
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
		return result(response, protocol.Handshake{Version: s.Version, ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, Capabilities: []string{"protocol.handshake", "endpoint.probe", "transfer.preview", "transfer.verify.sha256", "job.submit", "job.list", "job.get", "job.cancel", "job.retry", "log.read"}})
	case "endpoint.probe":
		return result(response, map[string]any{"ready": true})
	case "transfer.preview":
		return s.preview(response, request.Params)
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
	if err := validateSpec(submit.Spec); err != nil {
		response.Error = err.Error()
		return response
	}
	_, destination, err := worker.ResolvePaths(submit.Spec)
	if err != nil {
		response.Error = fmt.Sprintf("resolve transfer paths: %v", err)
		return response
	}
	if !submit.Spec.Overwrite {
		exists, err := pathExists(destination)
		if err != nil {
			response.Error = fmt.Sprintf("check destination: %v", err)
			return response
		}
		if exists {
			response.Error = fmt.Sprintf("destination already exists: %s; use --overwrite to allow it", destination)
			return response
		}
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
	job, err = s.startWorker(job)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	return result(response, job)
}

func (s Server) startWorker(job store.Job) (store.Job, error) {
	startErr := s.launch(job)
	if startErr == nil {
		// The RPC keeps the forwarded agent alive until the worker starts rsync.
		startErr = s.waitForWorkerReady(job.ID)
	}
	current, err := s.Store.Get(job.ID)
	if err != nil {
		return store.Job{}, err
	}
	if startErr != nil {
		if current.PID > 0 {
			_ = syscall.Kill(-current.PID, syscall.SIGTERM)
		}
		from := current.State
		current.State = store.Failed
		current.Error = startErr.Error()
		current.UpdatedAt = time.Now()
		if err := s.Store.Save(current); err != nil {
			return store.Job{}, err
		}
		_ = s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Failed, Message: "worker startup failed"})
		return current, startErr
	}
	return current, nil
}

func (s Server) preview(response protocol.Response, raw any) protocol.Response {
	data, err := json.Marshal(raw)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	var request protocol.TransferPreviewRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return errorResponse(response, fmt.Sprintf("invalid transfer.preview params: %v", err))
	}
	if err := validateSpec(request.Spec); err != nil {
		return errorResponse(response, err.Error())
	}
	source, destination, err := worker.ResolvePaths(request.Spec)
	if err != nil {
		return errorResponse(response, fmt.Sprintf("resolve transfer paths: %v", err))
	}
	exists, err := pathExists(destination)
	if err != nil {
		return errorResponse(response, fmt.Sprintf("check destination: %v", err))
	}
	runner := s.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	processResult, runErr := runner.Run(context.Background(), rsync.RemotePullWithOptions(request.Spec.ManagedConfig, source, destination, rsync.Options{DryRun: true, Contents: request.Spec.Contents}))
	preview := protocol.TransferPreview{Source: source, Destination: destination, DestinationExists: exists, ExitCode: processResult.Code, Stdout: string(processResult.Stdout), Stderr: string(processResult.Stderr)}
	if runErr == nil {
		preview.ExitCode = 0
	}
	return result(response, preview)
}

func validateSpec(spec protocol.TransferSpec) error {
	if spec.Engine != "rsync" || spec.Source == "" || spec.Destination == "" || !safeConfigPath(spec.ManagedConfig) {
		return fmt.Errorf("transfer requires rsync source, destination, and managed_config")
	}
	return nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func (s Server) launch(job store.Job) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, "worker", job.ID)
	readyReader, readyWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	defer readyReader.Close()
	defer readyWriter.Close()
	cmd.Stdin = readyReader
	cmd.Env = append(os.Environ(), "REMOTE_XFER_WORKER_START_GATE=1")
	stdout, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer stdout.Close()
	cmd.Stdout = stdout
	stderr, err := os.OpenFile(filepath.Join(s.Store.Root, job.ID, "stderr.log"), os.O_WRONLY|os.O_APPEND, 0600)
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
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		return err
	}
	if err := s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "worker_started", Message: fmt.Sprintf("pid=%d", current.PID)}); err != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		return err
	}
	_, err = readyWriter.Write([]byte{1})
	return err
}

func (s Server) waitForWorkerReady(id string) error {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		job, err := s.Store.Get(id)
		if err != nil {
			return err
		}
		if job.State == store.Running || job.State == store.Verifying || job.State == store.Completed || job.State == store.Failed || job.State == store.AuthRequired {
			// Give the child a short grace period after Start so the forwarded
			// agent can complete the inner SSH authentication before the RPC
			// channel is allowed to close.
			time.Sleep(750 * time.Millisecond)
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("worker did not become ready within 10 seconds")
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
	if j.State == store.Cancelled {
		return result(response, j)
	}
	if j.State != store.Submitted && j.State != store.Authenticating && j.State != store.Running && j.State != store.Verifying {
		return errorResponse(response, "job is not active")
	}
	if j.PID > 0 {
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
	j.Verification = nil
	j.PID = 0
	j.UpdatedAt = time.Now()
	if err := s.Store.Save(j); err != nil {
		return errorResponse(response, err.Error())
	}
	_ = s.Store.AppendEvent(id, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Submitted, Message: "retry requested"})
	j, err = s.startWorker(j)
	if err != nil {
		return errorResponse(response, err.Error())
	}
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
