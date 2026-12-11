package retention

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

const Age = 30 * 24 * time.Hour

type Candidate struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type Service struct {
	Jobs     *store.FileStore
	Versions string
	Current  string
	Now      time.Time
}

var versionName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func (s Service) Plan() ([]Candidate, error) {
	if s.Jobs == nil || s.Jobs.Root == "" || s.Versions == "" || s.Current == "" {
		return nil, fmt.Errorf("retention paths are required")
	}
	now := s.Now
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-Age)
	candidates := []Candidate{}
	preserveVersions := false
	entries, err := readDirIfExists(s.Jobs.Root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		job, err := s.Jobs.Get(entry.Name())
		if err != nil || job.ID != entry.Name() {
			// Corrupt or unfamiliar records require manual inspection.
			preserveVersions = true
			continue
		}
		if !terminal(job.State) || !groupGone(job.PID) || job.VerifyDir != "" {
			preserveVersions = true
			continue
		}
		if job.UpdatedAt.IsZero() || !job.UpdatedAt.Before(cutoff) {
			continue
		}
		candidates = append(candidates, Candidate{Kind: "job", Name: job.ID})
	}
	if preserveVersions {
		return candidates, nil
	}
	current, err := os.Readlink(s.Current)
	if err != nil {
		// Without a trustworthy current link, leave every runtime installed.
		return candidates, nil
	}
	if !filepath.IsAbs(current) {
		current = filepath.Join(filepath.Dir(s.Current), current)
	}
	current = filepath.Clean(current)
	versions := filepath.Clean(s.Versions)
	if filepath.Dir(filepath.Dir(current)) != versions || filepath.Base(current) != "route-xfer" {
		return candidates, nil
	}
	currentBinary, err := os.Lstat(current)
	if err != nil || !currentBinary.Mode().IsRegular() {
		return candidates, nil
	}
	entries, err = readDirIfExists(versions)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !versionName.MatchString(entry.Name()) || entry.Name() == "." || entry.Name() == ".." {
			continue
		}
		dir := filepath.Join(versions, entry.Name())
		if dir == filepath.Dir(current) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		binary, err := os.Lstat(filepath.Join(dir, "route-xfer"))
		if err != nil || !binary.Mode().IsRegular() {
			continue
		}
		candidates = append(candidates, Candidate{Kind: "runtime", Name: entry.Name()})
	}
	slices.SortFunc(candidates, func(a, b Candidate) int {
		if a.Kind != b.Kind {
			if a.Kind < b.Kind {
				return -1
			}
			return 1
		}
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return candidates, nil
}

// Apply rechecks each candidate immediately before removing its tool-owned path.
func (s Service) Apply() ([]Candidate, error) {
	if info, err := os.Lstat(s.Versions); err == nil {
		if !info.IsDir() {
			return nil, fmt.Errorf("retention root is not a directory: %s", s.Versions)
		}
		lock, err := os.OpenFile(filepath.Join(s.Versions, ".install.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			return nil, err
		}
		defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	planned, err := s.Plan()
	if err != nil {
		return nil, err
	}
	removed := make([]Candidate, 0, len(planned))
	for _, candidate := range planned {
		deleted, err := s.applyOne(candidate)
		if err != nil {
			return removed, err
		}
		if deleted {
			removed = append(removed, candidate)
		}
	}
	return removed, nil
}

func (s Service) applyOne(candidate Candidate) (bool, error) {
	var path string
	switch candidate.Kind {
	case "job":
		path = filepath.Join(s.Jobs.Root, candidate.Name)
		lock, err := os.OpenFile(filepath.Join(path, "job.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			return false, err
		}
		defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	case "runtime":
		path = filepath.Join(s.Versions, candidate.Name)
	default:
		return false, fmt.Errorf("unexpected retention candidate kind %q", candidate.Kind)
	}
	fresh, err := s.Plan()
	if err != nil {
		return false, err
	}
	if !slices.Contains(fresh, candidate) {
		return false, nil
	}
	if err := os.RemoveAll(path); err != nil {
		return false, fmt.Errorf("remove %s %s: %w", candidate.Kind, candidate.Name, err)
	}
	return true, nil
}

func readDirIfExists(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("retention root is not a directory: %s", path)
	}
	return os.ReadDir(path)
}

func terminal(state store.State) bool {
	return state == store.Completed || state == store.Failed || state == store.AuthRequired || state == store.Cancelled || state == store.Interrupted
}

func groupGone(pid int) bool {
	return pid == 0 || (pid > 0 && syscall.Kill(-pid, 0) == syscall.ESRCH)
}
