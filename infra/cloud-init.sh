# shellcheck shell=bash
# Runs once, as root, when the server is first made. Terraform puts the line
# region='...' above it. Changing this file does not touch a server that exists.
# Its output is in /var/log/cloud-init-output.log on the server. If it stopped
# half way it can be run again by hand: see docs/DEPLOY.md.
: "${region:?}"
set -euxo pipefail
export DEBIAN_FRONTEND=noninteractive

# Nothing runs this script a second time by itself, so one failed download, or
# Ubuntu's own updater holding apt's lock, must not leave the server half made.
retry() {
  local pause
  for pause in 10 20 40 80; do
    "$@" && return
    sleep "$pause"
  done
  "$@"
}

retry apt-get update
retry apt-get install -y docker.io docker-compose-v2

# The official AWS CLI. The snap service may still be starting.
snap wait system seed.loaded
retry snap install aws-cli --classic

# 2 GB of memory is enough to run SeatKZ but leaves little room while a new
# version starts beside the old one. A swap file in use can't be made again.
if [[ $(swapon --show=NAME --noheadings) != */swapfile* ]]; then
  fallocate -l 2G /swapfile
  chmod 600 /swapfile
  mkswap /swapfile
  swapon /swapfile
fi
grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' >>/etc/fstab

# Redis asks for this: without it, rewriting its file can fail when memory is low.
echo 'vm.overcommit_memory = 1' >/etc/sysctl.d/60-seatkz.conf
sysctl --system

# Ubuntu installs security updates by itself, but a new kernel only counts after
# a restart. 22:00 UTC is 3 in the morning in Almaty.
cat >/etc/apt/apt.conf.d/52seatkz-reboot <<'APT'
Unattended-Upgrade::Automatic-Reboot "true";
Unattended-Upgrade::Automatic-Reboot-Time "22:00";
APT

mkdir -p /opt/seatkz/releases /etc/seatkz
printf 'AWS_REGION=%s\n' "$region" >/etc/seatkz/host.env

cat >/etc/systemd/system/seatkz-backup.service <<'UNIT'
[Unit]
Description=Back up the SeatKZ database to S3
After=docker.service
# Nothing to back up until the first deployment.
ConditionPathExists=/opt/seatkz/current/backup.sh

[Service]
Type=oneshot
ExecStart=/bin/bash /opt/seatkz/current/backup.sh
UNIT

cat >/etc/systemd/system/seatkz-backup.timer <<'UNIT'
[Unit]
Description=Back up the SeatKZ database every hour

[Timer]
OnCalendar=hourly
RandomizedDelaySec=5min
# Catch up after the server was off.
Persistent=true

[Install]
WantedBy=timers.target
UNIT

systemctl daemon-reload
systemctl enable --now docker seatkz-backup.timer
