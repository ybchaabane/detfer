//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

func TestSSHDetachedTransferLifecycle(t *testing.T) {
	lab := startSSHLab(t)
	lab.setup(t)

	payload := []byte("ssh integration payload\n")
	if err := os.WriteFile(filepath.Join(lab.sourceRoot, "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	preview := lab.run(t, "cp", "--dry-run", "alpha-work:payload", "gamma-project:copied")
	if !bytes.Contains(preview, []byte("added")) && !bytes.Contains(preview, []byte("payload")) {
		t.Fatalf("unexpected preview: %s", preview)
	}

	var submitted store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--verify", "--json", "alpha-work:payload", "gamma-project:copied"), &submitted); err != nil {
		t.Fatal(err)
	}
	if submitted.ID == "" {
		t.Fatalf("detached submission lost job identity: %+v", submitted)
	}

	var reconnected store.Job
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := json.Unmarshal(lab.run(t, "status", submitted.ID, "--json"), &reconnected); err != nil {
			t.Fatal(err)
		}
		if reconnected.State == store.Completed {
			break
		}
		if reconnected.State == store.Failed || reconnected.State == store.AuthRequired {
			t.Fatalf("detached job failed: %+v", reconnected)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if reconnected.State != store.Completed || reconnected.Verification == nil || reconnected.Verification.Files != 1 {
		t.Fatalf("reconnected job = %+v", reconnected)
	}
	copied, err := os.ReadFile(filepath.Join(lab.destinationRoot, "copied"))
	if err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("copied bytes = %q, err = %v", copied, err)
	}

	if err := os.WriteFile(filepath.Join(lab.destinationRoot, "local-src"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	var localJob store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--verify", "--json", "gamma-project:local-src", "gamma-scratch:local-dst"), &localJob); err != nil {
		t.Fatal(err)
	}
	localJob = lab.wait(t, localJob.ID)
	if localJob.State != store.Completed {
		t.Fatalf("same-node job = %+v", localJob)
	}

	if err := os.WriteFile(filepath.Join(lab.sourceHome, ".ssh", "authorized_keys"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	authOut := lab.runFailure(t, "cp", "--json", "alpha-work:payload", "gamma-project:auth-fail")
	var authJob store.Job
	if err := json.Unmarshal(authOut, &authJob); err != nil {
		if !bytes.Contains(authOut, []byte("auth")) && !bytes.Contains(bytes.ToLower(authOut), []byte("permission denied")) {
			t.Fatalf("authentication failure was not reported: %s", authOut)
		}
	} else if authJob.State != store.AuthRequired && authJob.State != store.Failed {
		authJob = lab.wait(t, authJob.ID)
		if authJob.State != store.AuthRequired && authJob.State != store.Failed {
			t.Fatalf("expected authentication failure, got %+v from %s", authJob, authOut)
		}
	}
	if err := os.WriteFile(filepath.Join(lab.sourceHome, ".ssh", "authorized_keys"), lab.authorizedKeys, 0600); err != nil {
		t.Fatal(err)
	}
	if authJob.ID != "" {
		var retried store.Job
		if err := json.Unmarshal(lab.run(t, "retry", authJob.ID, "--json"), &retried); err != nil {
			t.Fatal(err)
		}
		retried = lab.wait(t, retried.ID)
		if retried.State != store.Completed {
			t.Fatalf("retry after authentication failure = %+v", retried)
		}
	}

	large := bytes.Repeat([]byte("0123456789abcdef"), 256*1024)
	if err := os.WriteFile(filepath.Join(lab.sourceRoot, "slow"), large, 0600); err != nil {
		t.Fatal(err)
	}
	var slow store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--bwlimit", "200k", "--json", "alpha-work:slow", "gamma-project:slow"), &slow); err != nil {
		t.Fatal(err)
	}
	if slow.State != store.Running && slow.State != store.Authenticating && slow.State != store.Submitted {
		slow = lab.status(t, slow.ID)
	}
	if slow.PID <= 0 {
		t.Fatalf("slow job has no worker pid: %+v", slow)
	}
	lab.killWorker(t, slow.PID)
	interrupted := lab.waitFor(t, slow.ID, store.Interrupted, store.Failed, store.Completed)
	if interrupted.State == store.Completed {
		t.Fatal("slow job completed before interruption")
	}
	var retriedSlow store.Job
	if err := json.Unmarshal(lab.run(t, "retry", interrupted.ID, "--json"), &retriedSlow); err != nil {
		t.Fatal(err)
	}
	retriedSlow = lab.wait(t, retriedSlow.ID)
	if retriedSlow.State != store.Completed {
		t.Fatalf("retry after interruption = %+v", retriedSlow)
	}

	var cancelJob store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--bwlimit", "200k", "--json", "alpha-work:slow", "gamma-project:cancelled"), &cancelJob); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(lab.run(t, "cancel", cancelJob.ID, "--json"), &cancelJob); err != nil {
		t.Fatal(err)
	}
	if cancelJob.State != store.Cancelled {
		t.Fatalf("cancel did not persist: %+v", cancelJob)
	}
	if err := json.Unmarshal(lab.run(t, "retry", cancelJob.ID, "--json"), &cancelJob); err != nil {
		t.Fatal(err)
	}
	cancelJob = lab.wait(t, cancelJob.ID)
	if cancelJob.State != store.Completed {
		t.Fatalf("cancelled job did not complete on retry: %+v", cancelJob)
	}
}

func TestSSHProxyJumpPull(t *testing.T) {
	lab := startSSHJumpLab(t)
	lab.setup(t)

	managed, err := os.ReadFile(filepath.Join(lab.executorHome, ".config/detfer/ssh/config"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(managed, []byte("Host jump\n")) || !bytes.Contains(managed, []byte("ProxyJump jump\n")) {
		t.Fatalf("managed SSH config omitted the jump hop:\n%s", managed)
	}

	payload := []byte("proxyjump payload\n")
	if err := os.WriteFile(filepath.Join(lab.sourceRoot, "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	var submitted store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--verify", "--json", "alpha-work:payload", "gamma-project:copied"), &submitted); err != nil {
		t.Fatal(err)
	}
	job := lab.wait(t, submitted.ID)
	if job.State != store.Completed || job.Verification == nil || job.Verification.Files != 1 {
		t.Fatalf("proxyjump job = %+v", job)
	}
	copied, err := os.ReadFile(filepath.Join(lab.destinationRoot, "copied"))
	if err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("copied bytes = %q, err = %v", copied, err)
	}
}

func TestSSHSourcePush(t *testing.T) {
	lab := startSSHLab(t)
	userKey := filepath.Join(lab.controllerHome, ".ssh", "id_ed25519")
	cfg := fmt.Sprintf(`[nodes.gamma]
ssh = "gamma"
public_key = "%s"

[nodes.alpha]
ssh = "alpha"
forward_agent = true
executor = true
public_key = "%s"

[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "%s"

[locations.alpha-work]
type = "filesystem"
node = "alpha"
root = "%s"
`, userKey+".pub", userKey+".pub", lab.destinationRoot, lab.sourceRoot)
	configPath := filepath.Join(lab.controllerHome, "config.toml")
	if err := os.WriteFile(configPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	lab.run(t, "setup", "alpha", "--targets", "alpha,gamma", "--binary", lab.binary)
	lab.run(t, "doctor", "alpha", "--targets", "alpha,gamma")

	payload := []byte("source push payload\n")
	if err := os.WriteFile(filepath.Join(lab.sourceRoot, "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	preview := lab.run(t, "cp", "--dry-run", "alpha-work:payload", "gamma-project:copied")
	if !bytes.Contains(preview, []byte("added")) && !bytes.Contains(preview, []byte("payload")) {
		t.Fatalf("unexpected preview: %s", preview)
	}
	var submitted store.Job
	if err := json.Unmarshal(lab.run(t, "cp", "--verify", "--json", "alpha-work:payload", "gamma-project:copied"), &submitted); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(submitted.ID, "alpha:") {
		t.Fatalf("push job ran on the wrong executor: %+v", submitted)
	}
	job := lab.wait(t, submitted.ID)
	if job.State != store.Completed || job.Verification == nil || job.Verification.Files != 1 {
		t.Fatalf("push job = %+v", job)
	}
	copied, err := os.ReadFile(filepath.Join(lab.destinationRoot, "copied"))
	if err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("copied bytes = %q, err = %v", copied, err)
	}
}

type sshLab struct {
	root, bin, controllerHome, sourceHome, executorHome, jumpHome string
	sourceRoot, destinationRoot, scratchRoot                      string
	binary                                                        string
	authorizedKeys                                                []byte
	env                                                           []string
	sourceCmd, executorCmd, jumpCmd                               *exec.Cmd
	agentPID                                                      string
}

func startSSHLab(t *testing.T) *sshLab {
	t.Helper()
	sshd := lookSSHD(t)
	for _, tool := range []string{"ssh", "scp", "ssh-keygen", "ssh-agent", "ssh-add", "ssh-keyscan", "rsync", "flock"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is unavailable")
		}
	}

	root := t.TempDir()
	lab := &sshLab{
		root:            root,
		bin:             filepath.Join(root, "bin"),
		controllerHome:  filepath.Join(root, "controller"),
		sourceHome:      filepath.Join(root, "source-home"),
		executorHome:    filepath.Join(root, "executor-home"),
		sourceRoot:      filepath.Join(root, "source-data"),
		destinationRoot: filepath.Join(root, "executor-data"),
		scratchRoot:     filepath.Join(root, "executor-scratch"),
	}
	for _, dir := range []string{lab.bin, filepath.Join(lab.controllerHome, ".ssh"), filepath.Join(lab.sourceHome, ".ssh"), filepath.Join(lab.executorHome, ".ssh"), lab.sourceRoot, lab.destinationRoot, lab.scratchRoot} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	sourcePort := freePort(t)
	executorPort := freePort(t)
	sourceKey := filepath.Join(root, "source-host")
	executorKey := filepath.Join(root, "executor-host")
	userKey := filepath.Join(lab.controllerHome, ".ssh", "id_ed25519")
	runCmd(t, "ssh-keygen", "-t", "ed25519", "-f", sourceKey, "-N", "", "-q")
	runCmd(t, "ssh-keygen", "-t", "ed25519", "-f", executorKey, "-N", "", "-q")
	runCmd(t, "ssh-keygen", "-t", "ed25519", "-f", userKey, "-N", "", "-q")
	pub, err := os.ReadFile(userKey + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	lab.authorizedKeys = pub
	for _, home := range []string{lab.sourceHome, lab.executorHome} {
		if err := os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"), pub, 0600); err != nil {
			t.Fatal(err)
		}
	}

	lab.sourceCmd = startSSHD(t, sshd, root, "source", sourcePort, lab.sourceHome, sourceKey)
	lab.executorCmd = startSSHD(t, sshd, root, "executor", executorPort, lab.executorHome, executorKey)
	t.Cleanup(func() { lab.close() })

	config := fmt.Sprintf(`Host alpha
    HostName 127.0.0.1
    Port %d
    User %s
    IdentityFile %s
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    UserKnownHostsFile %s

Host gamma
    HostName 127.0.0.1
    Port %d
    User %s
    IdentityFile %s
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    UserKnownHostsFile %s
`, sourcePort, currentUser(), userKey, filepath.Join(lab.controllerHome, ".ssh", "known_hosts"), executorPort, currentUser(), userKey, filepath.Join(lab.controllerHome, ".ssh", "known_hosts"))
	if err := os.WriteFile(filepath.Join(lab.controllerHome, ".ssh", "config"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	known := append(hostKeyLine(t, "alpha", sourcePort), hostKeyLine(t, "[127.0.0.1]:"+fmt.Sprint(sourcePort), sourcePort)...)
	known = append(known, hostKeyLine(t, "gamma", executorPort)...)
	known = append(known, hostKeyLine(t, "[127.0.0.1]:"+fmt.Sprint(executorPort), executorPort)...)
	if err := os.WriteFile(filepath.Join(lab.controllerHome, ".ssh", "known_hosts"), known, 0600); err != nil {
		t.Fatal(err)
	}

	writeSSHWrapper(t, lab.bin, "ssh", filepath.Join(lab.controllerHome, ".ssh", "config"))
	writeSSHWrapper(t, lab.bin, "scp", filepath.Join(lab.controllerHome, ".ssh", "config"))

	agent := exec.Command("ssh-agent", "-s")
	out, err := agent.Output()
	if err != nil {
		t.Fatal(err)
	}
	sock, pid := parseAgentEnv(string(out))
	lab.agentPID = pid
	add := exec.Command("ssh-add", userKey)
	add.Env = append(os.Environ(), "SSH_AUTH_SOCK="+sock)
	if output, err := add.CombinedOutput(); err != nil {
		t.Fatalf("ssh-add: %v: %s", err, output)
	}

	lab.binary = filepath.Join(lab.bin, "detfer")
	build := exec.Command("go", "build", "-o", lab.binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}

	cfg := fmt.Sprintf(`[nodes.gamma]
ssh = "gamma"
forward_agent = true
executor = true
public_key = "%s"

[nodes.alpha]
ssh = "alpha"
public_key = "%s"

[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "%s"

[locations.gamma-scratch]
type = "filesystem"
node = "gamma"
root = "%s"

[locations.alpha-work]
type = "filesystem"
node = "alpha"
root = "%s"
`, userKey+".pub", userKey+".pub", lab.destinationRoot, lab.scratchRoot, lab.sourceRoot)
	configPath := filepath.Join(lab.controllerHome, "config.toml")
	if err := os.WriteFile(configPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}

	lab.env = append(os.Environ(),
		"HOME="+lab.controllerHome,
		"DETFER_CONFIG="+configPath,
		"PATH="+lab.bin+":/usr/bin:/bin",
		"SSH_AUTH_SOCK="+sock,
	)
	return lab
}

func startSSHJumpLab(t *testing.T) *sshLab {
	t.Helper()
	lab := startSSHLab(t)
	sshd := lookSSHD(t)
	lab.jumpHome = filepath.Join(lab.root, "jump-home")
	if err := os.MkdirAll(filepath.Join(lab.jumpHome, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lab.jumpHome, ".ssh", "authorized_keys"), lab.authorizedKeys, 0600); err != nil {
		t.Fatal(err)
	}
	jumpPort := freePort(t)
	jumpKey := filepath.Join(lab.root, "jump-host")
	runCmd(t, "ssh-keygen", "-t", "ed25519", "-f", jumpKey, "-N", "", "-q")
	lab.jumpCmd = startSSHD(t, sshd, lab.root, "jump", jumpPort, lab.jumpHome, jumpKey)

	configPath := filepath.Join(lab.controllerHome, ".ssh", "config")
	existing, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	userKey := filepath.Join(lab.controllerHome, ".ssh", "id_ed25519")
	jumpHost := fmt.Sprintf(`
Host jump
    HostName 127.0.0.1
    Port %d
    User %s
    IdentityFile %s
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    UserKnownHostsFile %s
`, jumpPort, currentUser(), userKey, filepath.Join(lab.controllerHome, ".ssh", "known_hosts"))
	if err := os.WriteFile(configPath, append(existing, jumpHost...), 0600); err != nil {
		t.Fatal(err)
	}
	knownPath := filepath.Join(lab.controllerHome, ".ssh", "known_hosts")
	known, err := os.ReadFile(knownPath)
	if err != nil {
		t.Fatal(err)
	}
	known = append(known, hostKeyLine(t, "jump", jumpPort)...)
	known = append(known, hostKeyLine(t, "[127.0.0.1]:"+fmt.Sprint(jumpPort), jumpPort)...)
	if err := os.WriteFile(knownPath, known, 0600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(lab.controllerHome, "config.toml")
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(cfg), "[nodes.alpha]\nssh = \"alpha\"\npublic_key = ", "[nodes.jump]\nssh = \"jump\"\npublic_key = \""+userKey+".pub\"\n\n[nodes.alpha]\nssh = \"alpha\"\nproxy_jump = \"jump\"\npublic_key = ", 1)
	if updated == string(cfg) {
		t.Fatal("could not add proxy_jump to the lab config")
	}
	if err := os.WriteFile(cfgPath, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	return lab
}

func (lab *sshLab) setup(t *testing.T) {
	t.Helper()
	lab.run(t, "setup", "gamma", "--targets", "gamma,alpha", "--binary", lab.binary)
	lab.run(t, "doctor", "gamma", "--targets", "gamma,alpha")
}

func (lab *sshLab) run(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(lab.binary, args...)
	cmd.Env = lab.env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("detfer %v: %v: %s", args, err, output)
	}
	return output
}

func (lab *sshLab) runFailure(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(lab.binary, args...)
	cmd.Env = lab.env
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("detfer %v unexpectedly succeeded: %s", args, output)
	}
	return output
}

func (lab *sshLab) status(t *testing.T, id string) store.Job {
	t.Helper()
	var job store.Job
	if err := json.Unmarshal(lab.run(t, "status", id, "--json"), &job); err != nil {
		t.Fatal(err)
	}
	return job
}

func (lab *sshLab) wait(t *testing.T, id string) store.Job {
	t.Helper()
	return lab.waitFor(t, id, store.Completed, store.Failed, store.AuthRequired, store.Cancelled, store.Interrupted)
}

func (lab *sshLab) waitFor(t *testing.T, id string, states ...store.State) store.Job {
	t.Helper()
	want := map[store.State]bool{}
	for _, state := range states {
		want[state] = true
	}
	deadline := time.Now().Add(25 * time.Second)
	var job store.Job
	for time.Now().Before(deadline) {
		job = lab.status(t, id)
		if want[job.State] {
			return job
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %v: %+v", id, states, job)
	return job
}

func (lab *sshLab) killWorker(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, syscall.SIGKILL); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("could not interrupt worker %d", pid)
}

func (lab *sshLab) close() {
	if lab.executorCmd != nil && lab.executorCmd.Process != nil {
		_ = lab.executorCmd.Process.Kill()
		_, _ = lab.executorCmd.Process.Wait()
	}
	if lab.sourceCmd != nil && lab.sourceCmd.Process != nil {
		_ = lab.sourceCmd.Process.Kill()
		_, _ = lab.sourceCmd.Process.Wait()
	}
	if lab.jumpCmd != nil && lab.jumpCmd.Process != nil {
		_ = lab.jumpCmd.Process.Kill()
		_, _ = lab.jumpCmd.Process.Wait()
	}
	if lab.agentPID != "" {
		_ = exec.Command("kill", lab.agentPID).Run()
	}
}

func lookSSHD(t *testing.T) string {
	t.Helper()
	for _, path := range []string{"/usr/sbin/sshd", "/usr/bin/sshd"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	t.Skip("sshd is unavailable")
	return ""
}

func startSSHD(t *testing.T, sshd, root, name string, port int, home, hostKey string) *exec.Cmd {
	t.Helper()
	sftp := lookSFTPServer(t)
	conf := filepath.Join(root, name+"-sshd.conf")
	body := fmt.Sprintf(`Port %d
ListenAddress 127.0.0.1
HostKey %s
PidFile %s
AuthorizedKeysFile %s
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
StrictModes no
PubkeyAuthentication yes
AllowTcpForwarding yes
PrintMotd no
Subsystem sftp %s
SetEnv HOME=%s
`, port, hostKey, filepath.Join(root, name+"-sshd.pid"), filepath.Join(home, ".ssh", "authorized_keys"), sftp, home)
	if err := os.WriteFile(conf, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, name+"-sshd.log")
	cmd := exec.Command(sshd, "-f", conf, "-D", "-E", logPath)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "USER=" + currentUser()}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s sshd: %v", name, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return cmd
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	log, _ := os.ReadFile(logPath)
	t.Fatalf("%s sshd did not listen: %s", name, log)
	return nil
}

func lookSFTPServer(t *testing.T) string {
	t.Helper()
	for _, path := range []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/libexec/sftp-server"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	t.Fatal("sftp-server is unavailable")
	return ""
}

func writeSSHWrapper(t *testing.T, bin, name, config string) {
	t.Helper()
	helper := filepath.Join(bin, "ssh-config-needed")
	if _, err := os.Stat(helper); err != nil {
		script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
  case "$1" in
    -F) exit 1 ;;
    --) exit 0 ;;
    -b|-c|-D|-E|-e|-I|-i|-J|-L|-l|-m|-O|-o|-p|-Q|-R|-S|-W|-w)
      shift
      [ "$#" -gt 0 ] && shift
      ;;
    -*)
      shift
      ;;
    *)
      exit 0
      ;;
  esac
done
exit 0
`
		if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	real := "/usr/bin/" + name
	script := fmt.Sprintf(`#!/bin/sh
if %s "$@"; then
  exec %s -F %s "$@"
fi
exec %s "$@"
`, shellQuotePath(helper), real, shellQuotePath(config), real)
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

func hostKeyLine(t *testing.T, host string, port int) []byte {
	t.Helper()
	out, err := exec.Command("ssh-keyscan", "-p", fmt.Sprint(port), "-t", "ed25519", "127.0.0.1").Output()
	if err != nil {
		t.Fatalf("ssh-keyscan: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "ssh-ed25519" {
			return []byte(host + " " + fields[1] + " " + fields[2] + "\n")
		}
	}
	t.Fatalf("no host key for port %d: %s", port, out)
	return nil
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func parseAgentEnv(output string) (string, string) {
	var sock, pid string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSuffix(line, ";")
		if strings.HasPrefix(line, "SSH_AUTH_SOCK=") {
			sock = strings.TrimPrefix(strings.Split(line, ";")[0], "SSH_AUTH_SOCK=")
		}
		if strings.HasPrefix(line, "SSH_AGENT_PID=") {
			pid = strings.TrimPrefix(strings.Split(line, ";")[0], "SSH_AGENT_PID=")
		}
	}
	return sock, pid
}

func currentUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "nobody"
}

func runCmd(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, output)
	}
}

func shellQuotePath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}
