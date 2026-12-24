# shellcheck shell=bash
# Runs once, as root, when the server is first made. Terraform puts the line
# region='...' above it. Changing this file does not touch a server that exists.
# Its output is in /var/log/cloud-init-output.log on the server.
: "${region:?}"
set -euxo pipefail
export DEBIAN_FRONTEND=noninteractive

apt-get update
apt-get install -y docker.io docker-compose-v2

# The official AWS CLI. The snap service may still be starting.
snap wait system seed.loaded
snap install aws-cli --classic

# 2 GB of memory is enough to run SeatKZ but leaves little room while a new
# version starts beside the old one.
fallocate -l 2G /swapfile
chmod 600 /swapfile
mkswap /swapfile
swapon /swapfile
echo '/swapfile none swap sw 0 0' >>/etc/fstab

# Redis asks for this: without it, rewriting its file can fail when memory is low.
echo 'vm.overcommit_memory = 1' >/etc/sysctl.d/60-seatkz.conf
sysctl --system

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
