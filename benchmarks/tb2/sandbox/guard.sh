#!/bin/sh
set -eu
# Resolve the one configured host gateway before denying DNS. Never delegate
# DNS decisions to agent-controlled environment variables or resolv.conf.
HOST_IP=$(while read -r ip name rest; do case "$ip:$name" in *:*:*) ;; *:host.docker.internal) printf '%s' "$ip"; break;; esac; done < /etc/hosts)
case "$HOST_IP" in *:*) echo 'IPv4 host gateway required' >&2; exit 1;; esac
[ -n "$HOST_IP" ]
case "$MODEL_PORT:$ARTIFACT_PORT" in *[!0-9:]*|:*) exit 2;; esac
# Optional per-task package registry port (controlled PyPI proxy); absent for every other task.
PORTS="$MODEL_PORT, $ARTIFACT_PORT"
case "${PACKAGE_PORT:-}" in "") ;; *[!0-9]*) exit 2;; *) PORTS="$PORTS, $PACKAGE_PORT";; esac
nft -f - <<EOF
table inet lc_tb2 {
 chain output {
  type filter hook output priority -300; policy drop;
  udp dport 53 meta nftrace set 1 counter drop
  tcp dport 53 meta nftrace set 1 counter drop
  ip daddr 127.0.0.11 meta nftrace set 1 counter drop
  oifname "lo" counter accept
  ip daddr $HOST_IP tcp dport { $PORTS } counter accept
  meta nftrace set 1 counter drop
 }
}
EOF
nft list table inet lc_tb2
printf '%s\n' "$HOST_IP" > /tmp/host-ip
/bin/gost -C /opt/egress-sidecar/gost.yaml &
# This healthcheck marker is only published after the kernel rules exist.
touch /tmp/lc-tb2-ready
nft monitor trace &
printf '%s\n' "$!" > /tmp/lc-agent-trace.pid
exec sleep infinity
