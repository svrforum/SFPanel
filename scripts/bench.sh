#!/bin/bash
# bench.sh [go-test-args…]: runs the bench tests — handlers against the real
# ufw, fail2ban and netplan — inside a throwaway container, so nothing on this host
# changes. The container has its own network namespace: the rules ufw writes
# there are its own, not the host's, and so is the /etc/netplan it writes.
#
#   scripts/bench.sh                    every bench test
#   scripts/bench.sh -test.run BenchUFW -test.v      one of them
#
# Needs docker. Unit tests (make test) do not run these: they carry the
# `bench` build tag and skip unless SFPANEL_BENCH=1.
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
for pkg in firewall network; do
  CGO_ENABLED=0 go test -c -tags bench -o "$out/$pkg.test" "./internal/feature/$pkg/"
done
chmod -R a+rX "$out"
docker run --rm --cap-add NET_ADMIN --cap-add NET_RAW -v "$out":/bench:ro -e BENCH_ARGS="${*:--test.run Bench -test.v}" debian:12 bash -c '
  set -e
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq >/dev/null
  apt-get install -y -qq --no-install-recommends ufw fail2ban iptables python3-pyinotify netplan.io >/dev/null 2>&1
  # fail2ban: a file to watch instead of the journal, and the server itself.
  touch /var/log/auth.log
  printf "[DEFAULT]\nbackend = auto\n[sshd]\nenabled = true\nlogpath = /var/log/auth.log\n" > /etc/fail2ban/jail.d/bench.conf
  mkdir -p /run/fail2ban && fail2ban-server -b >/dev/null
  for _ in $(seq 1 40); do fail2ban-client ping >/dev/null 2>&1 && break; sleep 0.25; done
  status=0
  for t in /bench/*.test; do SFPANEL_BENCH=1 "$t" $BENCH_ARGS || status=1; done
  exit $status'
