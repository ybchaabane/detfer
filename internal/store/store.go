package store

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/protocol"
)

type State string

const (
	Submitted      State = "SUBMITTED"
	Authenticating State = "AUTHENTICATING"
	Running        State = "RUNNING"
	Verifying      State = "VERIFYING"
	Completed      State = "COMPLETED"
	AuthRequired   State = "AUTH_REQUIRED"
	Failed         State = "FAILED"
	Cancelled      State = "CANCELLED"
	Interrupted    State = "INTERRUPTED"
)

type Job struct {
	ID            string                `json:"id"`
	Executor      string                `json:"executor"`
	Route         model.Route           `json:"route"`
	Spec          protocol.TransferSpec `json:"spec"`
	WorkerVersion string                `json:"worker_version"`
	State         State                 `json:"state"`
	PID           int                   `json:"pid,omitempty"`
	PIDStart      string                `json:"pid_start,omitempty"`
	RsyncPID      int                   `json:"rsync_pid,omitempty"`
	RsyncStart    string                `json:"rsync_start,omitempty"`
	SSHPID        int                   `json:"ssh_pid,omitempty"`
	SSHStart      string                `json:"ssh_start,omitempty"`
	VerifyDir     string                `json:"verify_dir,omitempty"`
	ExitCode      *int                  `json:"exit_code,omitempty"`
	Error         string                `json:"error,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	LogTruncated  bool                  `json:"log_truncated,omitempty"`
	Progress      *Progress             `json:"progress,omitempty"`
	Verification  *Verification         `json:"verification,omitempty"`
}

type Verification struct {
	Algorithm   string    `json:"algorithm"`
	Files       int       `json:"files"`
	Directories int       `json:"directories"`
	Symlinks    int       `json:"symlinks"`
	CheckedAt   time.Time `json:"checked_at"`
}

type Progress struct {
	BytesTransferred int64     `json:"bytes_transferred"`
	TotalBytes       int64     `json:"total_bytes,omitempty"`
	Percent          float64   `json:"percent,omitempty"`
	CurrentFile      string    `json:"current_file,omitempty"`
	FilesTransferred int64     `json:"files_transferred,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Event struct {
	Time    time.Time `json:"time"`
	Type    string    `json:"type"`
	From    State     `json:"from,omitempty"`
	To      State     `json:"to,omitempty"`
	Message string    `json:"message,omitempty"`
}

type FileStore struct{ Root string }

var validID = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

func New(root string) *FileStore { return &FileStore{Root: root} }
func NewID(executor string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	if !validID.MatchString(executor) || executor == "" {
		return "", fmt.Errorf("invalid executor %q", executor)
	}
	return executor + ":" + hex.EncodeToString(b), nil
}
func (s *FileStore) dir(id string) (string, error) {
	if s == nil || s.Root == "" {
		return "", fmt.Errorf("job store root is required")
	}
	if !validID.MatchString(id) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid job id %q", id)
	}
	return filepath.Join(s.Root, id), nil
}
func (s *FileStore) Create(job Job) error {
	d, err := s.dir(job.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0700); err != nil {
		return err
	}
	for _, name := range []string{"events.jsonl", "stdout.log", "stderr.log"} {
		f, e := os.OpenFile(filepath.Join(d, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		f.Close()
	}
	return s.Save(job)
}
func (s *FileStore) Save(job Job) error {
	d, err := s.dir(job.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0700); err != nil {
		return err
	}
	return atomicJSON(filepath.Join(d, "job.json"), job)
}

// Update serializes read-modify-write operations across agent and worker processes.
func (s *FileStore) Update(id string, change func(*Job) error) (Job, error) {
	d, err := s.dir(id)
	if err != nil {
		return Job{}, err
	}
	lock, err := os.OpenFile(filepath.Join(d, "job.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Job{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return Job{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	job, err := s.Get(id)
	if err != nil {
		return Job{}, err
	}
	if err := change(&job); err != nil {
		return Job{}, err
	}
	if err := atomicJSON(filepath.Join(d, "job.json"), job); err != nil {
		return Job{}, err
	}
	return job, nil
}
func (s *FileStore) Get(id string) (Job, error) {
	d, err := s.dir(id)
	if err != nil {
		return Job{}, err
	}
	b, err := os.ReadFile(filepath.Join(d, "job.json"))
	if err != nil {
		return Job{}, err
	}
	var j Job
	if err := json.Unmarshal(b, &j); err != nil {
		return Job{}, err
	}
	return j, nil
}
func (s *FileStore) List() ([]Job, error) {
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, err
	}
	jobs := []Job{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		j, err := s.Get(e.Name())
		if err == nil {
			jobs = append(jobs, j)
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.Before(jobs[j].CreatedAt) })
	return jobs, nil
}
func (s *FileStore) AppendEvent(id string, event Event) error {
	d, err := s.dir(id)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(d, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s\n", b)
	return err
}
func (s *FileStore) AppendLog(id, stream string, data []byte) error {
	d, err := s.dir(id)
	if err != nil {
		return err
	}
	if stream != "stdout" && stream != "stderr" {
		return fmt.Errorf("invalid log stream %q", stream)
	}
	f, err := os.OpenFile(filepath.Join(d, stream+".log"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxLog = int64(10 << 20)
	info, _ := f.Stat()
	if info == nil {
		return fmt.Errorf("stat %s log: unavailable", stream)
	}
	if info.Size() >= maxLog {
		return nil
	}
	if int64(len(data))+info.Size() > maxLog {
		data = data[:maxLog-info.Size()]
		_, _ = s.Update(id, func(job *Job) error { job.LogTruncated = true; return nil })
	}
	_, err = f.Write(data)
	return err
}
func (s *FileStore) ReadLog(id, stream string, offset int64, limit int) ([]byte, int64, error) {
	d, err := s.dir(id)
	if err != nil {
		return nil, offset, err
	}
	if stream != "stdout" && stream != "stderr" {
		return nil, offset, fmt.Errorf("invalid log stream %q", stream)
	}
	f, err := os.Open(filepath.Join(d, stream+".log"))
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, 0); err != nil {
		return nil, offset, err
	}
	if limit <= 0 || limit > 64*1024 {
		limit = 64 * 1024
	}
	b := make([]byte, limit)
	n, err := f.Read(b)
	if err != nil && err.Error() != "EOF" {
		return nil, offset, err
	}
	return b[:n], offset + int64(n), nil
}

// ReadLogTail returns the last limit bytes of a stream. When the window starts
// mid-line, the partial first line is dropped if a later newline is present.
func (s *FileStore) ReadLogTail(id, stream string, limit int) ([]byte, int64, int64, error) {
	d, err := s.dir(id)
	if err != nil {
		return nil, 0, 0, err
	}
	if stream != "stdout" && stream != "stderr" {
		return nil, 0, 0, fmt.Errorf("invalid log stream %q", stream)
	}
	f, err := os.Open(filepath.Join(d, stream+".log"))
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, 0, err
	}
	if limit <= 0 || limit > 64*1024 {
		limit = 64 * 1024
	}
	size := info.Size()
	start := size - int64(limit)
	if start < 0 {
		start = 0
	}
	if start > 0 {
		peek := make([]byte, limit)
		n, err := f.ReadAt(peek, start)
		if err != nil && err.Error() != "EOF" {
			return nil, 0, 0, err
		}
		if i := bytes.IndexByte(peek[:n], '\n'); i >= 0 && i+1 < n {
			start += int64(i + 1)
		}
	}
	if _, err := f.Seek(start, 0); err != nil {
		return nil, 0, 0, err
	}
	b := make([]byte, limit)
	n, err := f.Read(b)
	if err != nil && err.Error() != "EOF" {
		return nil, 0, 0, err
	}
	return b[:n], start, start + int64(n), nil
}
func atomicJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "job-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
