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

	"github.com/ybchaabane/detfer/internal/engine/rsync"
	"github.com/ybchaabane/detfer/internal/preview"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/retention"
	"github.com/ybchaabane/detfer/internal/store"
	"github.com/ybchaabane/detfer/internal/worker"
	"time"
)

type Server struct {
	Version     string
	Runner      process.Runner
	Store       *store.FileStore
	Executor    string
	PreviewRoot string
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
	response := protocol.Response{ProtocolMajor: protocol.Major, ProtocolMinor: protocol.Minor, RequestID: request.RequestID}
	if request.ProtocolMajor != protocol.Major {
		response.Error = fmt.Sprintf("protocol major mismatch: local=%d remote=%d", protocol.Major, request.ProtocolMajor)
		return response
	}
	if request.ProtocolMinor > protocol.Minor {
		response.Error = fmt.Sprintf("protocol minor mismatch: local=%d remote=%d", protocol.Minor, request.ProtocolMinor)
		return response
	}
	switch request.Method {
	case "protocol.handshake":
		return result(response, protocol.Handshake{Version: s.Version, ProtocolMajor: protocol.Major, ProtocolMinor: protocol.Minor, Capabilities: []string{"protocol.handshake", "endpoint.probe", "transfer.preview", "transfer.preview.page", "transfer.local", "transfer.push", "transfer.verify.sha256", "transfer.rsync.flags", "job.submit", "job.list", "job.get", "job.cancel", "job.retry", "job.gc", "job.prune", "log.read", "log.tail"}})
	case "endpoint.probe":
		return result(response, map[string]any{"ready": true})
	case "transfer.preview":
		return s.preview(response, request.Params)
	case "transfer.preview.page":
		return s.previewPage(response, request.Params)
	case "job.submit":
		return s.submit(response, request.Params)
	case "job.list":
		return s.list(response)
	case "job.gc":
		return s.gc(response, request.Params)
	case "job.prune":
		return s.prune(response, request.Params)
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
	source, destination, err := worker.ResolveTransfer(context.Background(), s.runner(), submit.Spec)
	if err != nil {
		response.Error = fmt.Sprintf("resolve transfer paths: %v", err)
		return response
	}
	if submit.Spec.Local {
		if err := worker.ValidateLocalPaths(source, destination); err != nil {
			return errorResponse(response, err.Error())
		}
	}
	if !submit.Spec.Overwrite {
		exists, _, err := destinationState(context.Background(), s.runner(), submit.Spec, destination)
		if err != nil {
			return errorResponse(response, fmt.Sprintf("check destination: %v", err))
		}
		if exists {
			return errorResponse(response, fmt.Sprintf("destination already exists: %s; use --overwrite to allow it", destination))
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
		// The RPC keeps the forwarded agent alive until second-hop SSH authenticates.
		startErr = s.waitForWorkerReady(job.ID)
	}
	current, err := s.Store.Get(job.ID)
	if err != nil {
		return store.Job{}, err
	}
	if startErr != nil {
		if current.PID > 0 && current.PIDStart != "" {
			if start, alive, _ := process.Identity(current.PID); alive && start == current.PIDStart {
				if err := syscall.Kill(-current.PID, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
					return current, err
				}
				if !waitGroupGone(current.PID, 3*time.Second) {
					if err := syscall.Kill(-current.PID, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
						return current, err
					}
					if !waitGroupGone(current.PID, 3*time.Second) {
						return current, fmt.Errorf("worker startup failed and process group remained after SIGKILL: %w", startErr)
					}
				}
			}
		}
		if current.PID > 0 && syscall.Kill(-current.PID, 0) != syscall.ESRCH {
			return current, fmt.Errorf("worker startup failed but process group is still present: %w", startErr)
		}
		if err := cleanupVerifyDir(current.VerifyDir); err != nil {
			return current, err
		}
		from := current.State
		_, err := s.Store.Update(job.ID, func(j *store.Job) error {
			if !active(j.State) {
				return nil
			}
			from = j.State
			j.State = store.Failed
			j.Error = startErr.Error()
			j.VerifyDir = ""
			j.UpdatedAt = time.Now()
			return nil
		})
		if err != nil {
			return store.Job{}, err
		}
		if active(from) {
			_ = s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Failed, Message: "worker startup failed"})
		}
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
	source, destination, err := worker.ResolveTransfer(context.Background(), s.runner(), request.Spec)
	if err != nil {
		return errorResponse(response, fmt.Sprintf("resolve transfer paths: %v", err))
	}
	if request.Spec.Local {
		if err := worker.ValidateLocalPaths(source, destination); err != nil {
			return errorResponse(response, err.Error())
		}
	}
	exists, isDir, err := destinationState(context.Background(), s.runner(), request.Spec, destination)
	if err != nil {
		return errorResponse(response, fmt.Sprintf("check destination: %v", err))
	}
	options := rsync.Options{DryRun: true, Contents: request.Spec.Contents, Exclude: request.Spec.Exclude, BWLimit: request.Spec.BWLimit, Compress: request.Spec.Compress, Checksum: request.Spec.Checksum}
	command := rsync.RemotePullWithOptions(request.Spec.ManagedConfig, source, destination, options)
	if request.Spec.Push {
		command = rsync.RemotePushWithOptions(request.Spec.ManagedConfig, source, destination, options)
	}
	if request.Spec.Local {
		command = rsync.LocalCopyWithOptions(source, destination, options)
	}
	previewResult, err := s.previewService().Create(context.Background(), command, source, destination, exists, request.Spec.Overwrite, request.Spec.Contents, isDir)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	space := preview.Measure(context.Background(), s.runner(), request.Spec, source, destination)
	previewResult.SourceBytes = space.SourceBytes
	previewResult.DestFreeBytes = space.DestFreeBytes
	previewResult.SpaceKnown = space.Known
	previewResult.Executor = s.Executor
	return result(response, previewResult)
}

func (s Server) runner() process.Runner {
	if s.Runner != nil {
		return s.Runner
	}
	return process.OSRunner{}
}

func (s Server) previewService() preview.Service {
	root := s.PreviewRoot
	if root == "" && s.Store != nil {
		root = filepath.Join(filepath.Dir(s.Store.Root), "previews")
	}
	if root == "" {
		root = filepath.Join(os.TempDir(), fmt.Sprintf("detfer-preview-%d", os.Getuid()))
	}
	return preview.Service{Root: root, Runner: s.Runner}
}

func (s Server) previewPage(response protocol.Response, raw any) protocol.Response {
	data, err := json.Marshal(raw)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	var request protocol.PreviewPageRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return errorResponse(response, err.Error())
	}
	_ = s.previewService().Cleanup()
	page, err := s.previewService().Page(request)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	return result(response, page)
}

func validateSpec(spec protocol.TransferSpec) error {
	if spec.Engine != "rsync" || spec.Source == "" || spec.Destination == "" {
		return fmt.Errorf("transfer requires rsync source and destination")
	}
	if spec.SourceRoot == "" || spec.SourcePath == "" || spec.DestinationRoot == "" || spec.DestinationPath == "" {
		return fmt.Errorf("transfer path metadata is incomplete")
	}
	if err := rsync.ValidateFlags(spec.Exclude, spec.BWLimit); err != nil {
		return err
	}
	if spec.Local {
		return nil
	}
	if !safeConfigPath(spec.ManagedConfig) {
		return fmt.Errorf("transfer requires rsync source, destination, and managed_config")
	}
	want, err := managedConfigPath()
	if err != nil {
		return err
	}
	if spec.ManagedConfig != want {
		return fmt.Errorf("transfer requires the tool-owned managed SSH config")
	}
	return nil
}

func managedConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve executor home: %w", err)
	}
	return filepath.Join(home, ".config/detfer/ssh/config"), nil
}

func destinationState(ctx context.Context, runner process.Runner, spec protocol.TransferSpec, destination string) (bool, bool, error) {
	if spec.Push {
		return worker.RemotePathState(ctx, runner, spec.ManagedConfig, destination)
	}
	info, err := os.Stat(destination)
	if err == nil {
		return true, info.IsDir(), nil
	}
	if os.IsNotExist(err) {
		return false, false, nil
	}
	return false, false, err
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
	cmd.Env = append(os.Environ(), "DETFER_WORKER_START_GATE=1")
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
	go func() { _ = cmd.Wait() }()
	start, alive, err := process.Identity(cmd.Process.Pid)
	if err != nil || !alive {
		_ = cmd.Process.Kill()
		if err == nil {
			err = fmt.Errorf("worker exited before its identity could be recorded")
		}
		return fmt.Errorf("identify worker process: %v", err)
	}
	current, err := s.Store.Update(job.ID, func(j *store.Job) error {
		j.PID = cmd.Process.Pid
		j.PIDStart = start
		j.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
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
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		job, err := s.Store.Get(id)
		if err != nil {
			return err
		}
		if job.State == store.Running || job.State == store.Verifying || job.State == store.Completed || job.State == store.Failed || job.State == store.AuthRequired {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("worker did not become ready within 90 seconds")
}
func (s Server) list(response protocol.Response) protocol.Response {
	if s.Store == nil {
		return errorResponse(response, "job store is unavailable")
	}
	if err := s.reconcile(); err != nil {
		return errorResponse(response, err.Error())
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
	if err := s.reconcileOne(id); err != nil {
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
	if j.PID <= 0 || j.PIDStart == "" {
		return errorResponse(response, "worker identity unavailable; refusing to signal a bare PID")
	}
	start, alive, err := process.Identity(j.PID)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	if !alive || start != j.PIDStart {
		return errorResponse(response, "worker identity changed; run gc to reconcile")
	}
	if err := syscall.Kill(-j.PID, syscall.SIGTERM); err != nil {
		return errorResponse(response, err.Error())
	}
	if !waitGroupGone(j.PID, 3*time.Second) {
		if err := syscall.Kill(-j.PID, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return errorResponse(response, err.Error())
		}
		if !waitGroupGone(j.PID, 3*time.Second) {
			return errorResponse(response, "worker process group remained after SIGKILL")
		}
	}
	if err := cleanupVerifyDir(j.VerifyDir); err != nil {
		return errorResponse(response, fmt.Sprintf("worker stopped but verification socket cleanup failed: %v", err))
	}
	from := j.State
	j, err = s.Store.Update(id, func(current *store.Job) error {
		if current.State == store.Completed {
			return fmt.Errorf("job completed while cancellation was in progress")
		}
		from = current.State
		current.State = store.Cancelled
		current.VerifyDir = ""
		current.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
		return errorResponse(response, err.Error())
	}
	_ = s.Store.AppendEvent(id, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Cancelled, Message: "cancel requested"})
	return result(response, j)
}
func waitGroupGone(pgid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pgid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return syscall.Kill(-pgid, 0) == syscall.ESRCH
}

func ownedGroupMember(job store.Job) (bool, error) {
	for _, child := range []struct {
		pid   int
		start string
	}{
		{job.RsyncPID, job.RsyncStart},
		{job.SSHPID, job.SSHStart},
	} {
		if child.pid <= 0 || child.start == "" {
			continue
		}
		info, err := process.Inspect(child.pid)
		if err != nil {
			return false, err
		}
		if info.Alive && info.Start == child.start && info.Group == job.PID && info.Session == job.PID {
			return true, nil
		}
	}
	return false, nil
}

// stopOrphanGroup signals only a group still anchored by a recorded child.
func stopOrphanGroup(job store.Job) error {
	if job.PID <= 0 || syscall.Kill(-job.PID, 0) == syscall.ESRCH {
		return nil
	}
	owned, err := ownedGroupMember(job)
	if err != nil {
		return err
	}
	if !owned {
		return fmt.Errorf("process group %d remains but no recorded child identifies it; retry is blocked", job.PID)
	}
	// Recheck the anchor immediately before signalling to avoid using a stale PID.
	owned, err = ownedGroupMember(job)
	if err != nil {
		return err
	}
	if !owned {
		return fmt.Errorf("process group %d changed while inspecting it; retry is blocked", job.PID)
	}
	if err := syscall.Kill(-job.PID, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
		return err
	}
	if waitGroupGone(job.PID, 3*time.Second) {
		return nil
	}
	owned, err = ownedGroupMember(job)
	if err != nil {
		return err
	}
	if !owned {
		if syscall.Kill(-job.PID, 0) == syscall.ESRCH {
			return nil
		}
		return fmt.Errorf("process group %d remains after TERM without a recorded live child; retry is blocked", job.PID)
	}
	if err := syscall.Kill(-job.PID, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		return err
	}
	if !waitGroupGone(job.PID, 3*time.Second) {
		return fmt.Errorf("process group %d remained after SIGKILL", job.PID)
	}
	return nil
}

func active(state store.State) bool {
	return state == store.Submitted || state == store.Authenticating || state == store.Running || state == store.Verifying
}

func (s Server) reconcile() error {
	jobs, err := s.Store.List()
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.reconcileOne(job.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s Server) reconcileOne(id string) error {
	job, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	if !active(job.State) || time.Since(job.UpdatedAt) < 2*time.Second {
		return nil
	}
	if job.PID == 0 {
		return nil
	}
	start, alive, err := process.Identity(job.PID)
	if err != nil {
		return err
	}
	if alive && (job.PIDStart == "" || start == job.PIDStart) {
		return nil
	}
	cleanupErr := stopOrphanGroup(job)
	from := job.State
	changed := false
	_, err = s.Store.Update(id, func(j *store.Job) error {
		if active(j.State) && j.PID == job.PID && j.PIDStart == job.PIDStart {
			from = j.State
			j.State = store.Interrupted
			j.Error = "worker exited without recording a result"
			if cleanupErr != nil {
				j.Error += "; " + cleanupErr.Error()
			}
			j.UpdatedAt = time.Now()
			changed = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		_ = s.Store.AppendEvent(id, store.Event{Time: time.Now(), Type: "state_change", From: from, To: store.Interrupted, Message: "worker disappeared"})
		if cleanupErr == nil && syscall.Kill(-job.PID, 0) == syscall.ESRCH {
			if err := cleanupVerifyDir(job.VerifyDir); err != nil {
				return err
			}
			_, _ = s.Store.Update(id, func(j *store.Job) error { j.VerifyDir = ""; return nil })
		}
	}
	return nil
}

func cleanupVerifyDir(dir string) error {
	if dir == "" {
		return nil
	}
	base := filepath.Base(dir)
	if !strings.HasPrefix(base, "detfer-verify-") || dir != filepath.Join(os.TempDir(), base) {
		return fmt.Errorf("refusing unexpected verification directory %q", dir)
	}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("verification path is not a directory: %q", dir)
	}
	return os.RemoveAll(dir)
}

type gcCandidate struct {
	JobID  string      `json:"job_id"`
	State  store.State `json:"state"`
	Action string      `json:"action"`
}

func (s Server) gc(response protocol.Response, raw any) protocol.Response {
	var options struct {
		DryRun bool `json:"dry_run"`
	}
	if data, err := json.Marshal(raw); err == nil {
		_ = json.Unmarshal(data, &options)
	}
	if !options.DryRun {
		_ = s.previewService().Cleanup()
	}
	jobs, err := s.Store.List()
	if err != nil {
		return errorResponse(response, err.Error())
	}
	candidates := []gcCandidate{}
	for _, job := range jobs {
		if !active(job.State) && job.PID > 0 && syscall.Kill(-job.PID, 0) != syscall.ESRCH {
			owned, err := ownedGroupMember(job)
			if err != nil {
				return errorResponse(response, err.Error())
			}
			action := "process group present without a matching recorded child; leave untouched"
			if owned {
				action = "stop orphaned job process group"
			}
			candidates = append(candidates, gcCandidate{JobID: job.ID, State: job.State, Action: action})
			if !options.DryRun && owned {
				if err := stopOrphanGroup(job); err != nil {
					return errorResponse(response, err.Error())
				}
				if err := cleanupVerifyDir(job.VerifyDir); err != nil {
					return errorResponse(response, err.Error())
				}
				_, _ = s.Store.Update(job.ID, func(j *store.Job) error { j.VerifyDir = ""; return nil })
			}
			continue
		}
		if !active(job.State) && job.VerifyDir != "" && (job.PID <= 0 || syscall.Kill(-job.PID, 0) == syscall.ESRCH) {
			candidates = append(candidates, gcCandidate{JobID: job.ID, State: job.State, Action: "remove orphaned verification socket"})
			if !options.DryRun {
				if err := cleanupVerifyDir(job.VerifyDir); err != nil {
					return errorResponse(response, err.Error())
				}
				_, _ = s.Store.Update(job.ID, func(j *store.Job) error { j.VerifyDir = ""; return nil })
			}
			continue
		}
		if !active(job.State) || job.PID <= 0 || time.Since(job.UpdatedAt) < 2*time.Second {
			continue
		}
		start, alive, err := process.Identity(job.PID)
		if err != nil {
			return errorResponse(response, err.Error())
		}
		if alive && (job.PIDStart == "" || start == job.PIDStart) {
			continue
		}
		candidates = append(candidates, gcCandidate{JobID: job.ID, State: job.State, Action: "mark INTERRUPTED; keep partial destination"})
		if !options.DryRun {
			if err := s.reconcileOne(job.ID); err != nil {
				return errorResponse(response, err.Error())
			}
		}
	}
	return result(response, candidates)
}

func (s Server) prune(response protocol.Response, raw any) protocol.Response {
	var options struct {
		Apply bool `json:"apply"`
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return errorResponse(response, err.Error())
	}
	if err := json.Unmarshal(data, &options); err != nil {
		return errorResponse(response, err.Error())
	}
	if options.Apply {
		_ = s.previewService().Cleanup()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return errorResponse(response, err.Error())
	}
	service := retention.Service{
		Jobs:     s.Store,
		Versions: filepath.Join(home, ".local/libexec/detfer/versions"),
		Current:  filepath.Join(home, ".local/bin/detfer"),
	}
	var candidates []retention.Candidate
	if options.Apply {
		candidates, err = service.Apply()
	} else {
		candidates, err = service.Plan()
	}
	if err != nil {
		return errorResponse(response, err.Error())
	}
	return result(response, candidates)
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
	if j.State != store.Failed && j.State != store.AuthRequired && j.State != store.Interrupted && j.State != store.Cancelled {
		return errorResponse(response, "job is not retryable")
	}
	if j.PID > 0 {
		start, alive, err := process.Identity(j.PID)
		if err != nil {
			return errorResponse(response, err.Error())
		}
		if alive && start == j.PIDStart {
			return errorResponse(response, "previous worker is still alive; retry is blocked")
		}
		if err := stopOrphanGroup(j); err != nil {
			return errorResponse(response, err.Error())
		}
	}
	if err := cleanupVerifyDir(j.VerifyDir); err != nil {
		return errorResponse(response, err.Error())
	}
	from := j.State
	j, err = s.Store.Update(id, func(current *store.Job) error {
		if current.State != store.Failed && current.State != store.AuthRequired && current.State != store.Interrupted && current.State != store.Cancelled {
			return fmt.Errorf("job is not retryable")
		}
		current.State = store.Submitted
		current.Error = ""
		current.ExitCode = nil
		current.Verification = nil
		current.PID = 0
		current.PIDStart = ""
		current.RsyncPID = 0
		current.RsyncStart = ""
		current.SSHPID = 0
		current.SSHStart = ""
		current.VerifyDir = ""
		current.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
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
	var (
		data  []byte
		start = p.Offset
		next  int64
	)
	if p.Tail {
		data, start, next, err = s.Store.ReadLogTail(p.JobID, p.Stream, p.Limit)
	} else {
		data, next, err = s.Store.ReadLog(p.JobID, p.Stream, p.Offset, p.Limit)
	}
	if err != nil {
		return errorResponse(response, err.Error())
	}
	chunk := protocol.LogChunk{Data: string(data), Offset: start, NextOffset: next, EOF: len(data) == 0}
	if job, getErr := s.Store.Get(p.JobID); getErr == nil {
		chunk.Truncated = job.LogTruncated
	}
	return result(response, chunk)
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
