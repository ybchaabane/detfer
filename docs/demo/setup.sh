#!/usr/bin/env bash
# Start two local OpenSSH daemons named alpha and gamma, then install detfer
# on gamma. The recording uses this isolated environment so hostnames stay
# generic and the real user SSH config is left untouched.
set -euo pipefail

ROOT=${DETFER_DEMO_ROOT:-/tmp/detfer-demo}
REPO=$(cd "$(dirname "$0")/../.." && pwd)
USER_NAME=$(id -un)
ALPHA_PORT=${DETFER_DEMO_ALPHA_PORT:-22021}
GAMMA_PORT=${DETFER_DEMO_GAMMA_PORT:-22022}

if [[ -x "$ROOT/teardown.sh" ]]; then
  "$ROOT/teardown.sh" || true
fi
# A previous run can leave listeners behind if the pid files were removed.
pkill -f "sshd -f $ROOT/alpha-sshd.conf" 2>/dev/null || true
pkill -f "sshd -f $ROOT/gamma-sshd.conf" 2>/dev/null || true

rm -rf "$ROOT"
mkdir -p "$ROOT"/{bin,home/.ssh,home/.config/detfer,alpha-home/.ssh,gamma-home/.ssh,alpha-data/dataset/frames,gamma-data}

ssh-keygen -t ed25519 -f "$ROOT/alpha-host" -N "" -q
ssh-keygen -t ed25519 -f "$ROOT/gamma-host" -N "" -q
ssh-keygen -t ed25519 -f "$ROOT/home/.ssh/id_ed25519" -N "" -q
cp "$ROOT/home/.ssh/id_ed25519.pub" "$ROOT/alpha-home/.ssh/authorized_keys"
cp "$ROOT/home/.ssh/id_ed25519.pub" "$ROOT/gamma-home/.ssh/authorized_keys"
chmod 700 "$ROOT/home/.ssh" "$ROOT/alpha-home" "$ROOT/alpha-home/.ssh" "$ROOT/gamma-home" "$ROOT/gamma-home/.ssh"
chmod 600 "$ROOT/home/.ssh/id_ed25519" "$ROOT/alpha-home/.ssh/authorized_keys" "$ROOT/gamma-home/.ssh/authorized_keys"

sftp_server=
for candidate in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/libexec/sftp-server; do
  if [[ -x $candidate ]]; then
    sftp_server=$candidate
    break
  fi
done
if [[ -z $sftp_server ]]; then
  echo "sftp-server is unavailable" >&2
  exit 1
fi

write_sshd() {
  local name=$1 port=$2 home=$3 hostkey=$4
  cat > "$ROOT/${name}-sshd.conf" <<EOF
Port $port
ListenAddress 127.0.0.1
HostKey $hostkey
PidFile $ROOT/${name}-sshd.pid
AuthorizedKeysFile $home/.ssh/authorized_keys
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
StrictModes no
PubkeyAuthentication yes
PrintMotd no
Subsystem sftp $sftp_server
SetEnv HOME=$home
EOF
}

write_sshd alpha "$ALPHA_PORT" "$ROOT/alpha-home" "$ROOT/alpha-host"
write_sshd gamma "$GAMMA_PORT" "$ROOT/gamma-home" "$ROOT/gamma-host"
/usr/bin/sshd -f "$ROOT/alpha-sshd.conf" -E "$ROOT/alpha-sshd.log"
/usr/bin/sshd -f "$ROOT/gamma-sshd.conf" -E "$ROOT/gamma-sshd.log"

cat > "$ROOT/home/.ssh/config" <<EOF
Host alpha
    HostName 127.0.0.1
    Port $ALPHA_PORT
    User $USER_NAME
    IdentityFile $ROOT/home/.ssh/id_ed25519
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    UserKnownHostsFile $ROOT/home/.ssh/known_hosts

Host gamma
    HostName 127.0.0.1
    Port $GAMMA_PORT
    User $USER_NAME
    IdentityFile $ROOT/home/.ssh/id_ed25519
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    UserKnownHostsFile $ROOT/home/.ssh/known_hosts
EOF
chmod 600 "$ROOT/home/.ssh/config"

record_host_key() {
  local alias=$1 port=$2
  local key
  key=$(ssh-keyscan -p "$port" -t ed25519 127.0.0.1 2>/dev/null | awk '/^[^#].*ssh-ed25519/ {print $2, $3; exit}')
  printf '%s %s\n' "$alias" "$key"
  printf '[127.0.0.1]:%s %s\n' "$port" "$key"
  printf '127.0.0.1 %s\n' "$key"
}

# OpenSSH on this system reads the passwd home, not $HOME. The wrapper keeps
# controller SSH on the demo config without touching the real user config.
cat > "$ROOT/bin/ssh-config-needed" <<'EOF'
#!/bin/sh
# Return success when the local ssh/scp options do not already include -F.
# Stop at the destination so a remote command's -F is ignored.
while [ "$#" -gt 0 ]; do
  case "$1" in
    -F) exit 1 ;;
    --) exit 0 ;;
    -b|-c|-D|-E|-e|-F|-I|-i|-J|-L|-l|-m|-O|-o|-p|-Q|-R|-S|-W|-w)
      shift
      [ "$#" -gt 0 ] && shift
      ;;
    -*)
      shift
      ;;
    *) exit 0 ;;
  esac
done
exit 0
EOF
chmod 700 "$ROOT/bin/ssh-config-needed"
cat > "$ROOT/bin/ssh" <<EOF
#!/bin/sh
if "$ROOT/bin/ssh-config-needed" "\$@"; then
  exec /usr/bin/ssh -F "$ROOT/home/.ssh/config" "\$@"
fi
exec /usr/bin/ssh "\$@"
EOF
chmod 700 "$ROOT/bin/ssh"
cat > "$ROOT/bin/scp" <<EOF
#!/bin/sh
if "$ROOT/bin/ssh-config-needed" "\$@"; then
  exec /usr/bin/scp -F "$ROOT/home/.ssh/config" "\$@"
fi
exec /usr/bin/scp "\$@"
EOF
chmod 700 "$ROOT/bin/scp"
{
  record_host_key alpha "$ALPHA_PORT"
  record_host_key gamma "$GAMMA_PORT"
} > "$ROOT/home/.ssh/known_hosts"
chmod 600 "$ROOT/home/.ssh/known_hosts"

eval "$(ssh-agent -s)" >/dev/null
cat > "$ROOT/agent.env" <<EOF
SSH_AUTH_SOCK=$SSH_AUTH_SOCK
SSH_AGENT_PID=$SSH_AGENT_PID
EOF
ssh-add "$ROOT/home/.ssh/id_ed25519" >/dev/null

printf 'frame,value\n1,12.5\n2,13.0\n' > "$ROOT/alpha-data/dataset/measurements.csv"
printf 'demo transfer from alpha to gamma\n' > "$ROOT/alpha-data/dataset/notes.txt"
dd if=/dev/urandom of="$ROOT/alpha-data/dataset/frames/run-01.bin" bs=1M count=6 status=none

cat > "$ROOT/home/.config/detfer/config.toml" <<EOF
[nodes.gamma]
ssh = "gamma"
forward_agent = true
executor = true
public_key = "$ROOT/home/.ssh/id_ed25519.pub"

[nodes.alpha]
ssh = "alpha"
public_key = "$ROOT/home/.ssh/id_ed25519.pub"

[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "$ROOT/gamma-data"

[locations.alpha-work]
type = "filesystem"
node = "alpha"
root = "$ROOT/alpha-data"
EOF

(cd "$REPO" && CGO_ENABLED=0 go build -o "$ROOT/bin/detfer" .)

cat > "$ROOT/env.sh" <<EOF
export HOME="$ROOT/home"
export DETFER_CONFIG="$ROOT/home/.config/detfer/config.toml"
export PATH="$ROOT/bin:/usr/bin:/bin:\$PATH"
export SSH_AUTH_SOCK="$SSH_AUTH_SOCK"
export SSH_AGENT_PID="$SSH_AGENT_PID"
export TERM=xterm-256color
unset NO_COLOR
export PS1='demo\$ '
EOF

cat > "$ROOT/teardown.sh" <<EOF
#!/usr/bin/env bash
set -euo pipefail
ROOT="$ROOT"
if [[ -f "\$ROOT/gamma-sshd.pid" ]]; then kill "\$(cat "\$ROOT/gamma-sshd.pid")" 2>/dev/null || true; fi
if [[ -f "\$ROOT/alpha-sshd.pid" ]]; then kill "\$(cat "\$ROOT/alpha-sshd.pid")" 2>/dev/null || true; fi
pkill -f "sshd -f \$ROOT/alpha-sshd.conf" 2>/dev/null || true
pkill -f "sshd -f \$ROOT/gamma-sshd.conf" 2>/dev/null || true
if [[ -f "\$ROOT/agent.env" ]]; then
  SSH_AUTH_SOCK=\$(awk -F= '/^SSH_AUTH_SOCK=/{print \$2}' "\$ROOT/agent.env")
  SSH_AGENT_PID=\$(awk -F= '/^SSH_AGENT_PID=/{print \$2}' "\$ROOT/agent.env")
  export SSH_AUTH_SOCK SSH_AGENT_PID
  ssh-agent -k >/dev/null 2>&1 || true
fi
EOF
chmod 700 "$ROOT/teardown.sh"

# shellcheck disable=SC1091
source "$ROOT/env.sh"
"$ROOT/bin/detfer" setup gamma --targets gamma,alpha --binary "$ROOT/bin/detfer"
"$ROOT/bin/detfer" doctor gamma --targets gamma,alpha

echo "demo environment ready in $ROOT"
