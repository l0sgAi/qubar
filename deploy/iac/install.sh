#!/usr/bin/env bash
# 仅在已核验输入的 linux/amd64 Python 容器中使用，不向上游补齐缺包。
set -euo pipefail
pip install --no-cache-dir --no-index --require-hashes --find-links=/offline -r /opt/requirements.lock
pip check
mkdir -p /tmp/posix /opt/collections
tar xzf /offline/posix.tar.gz --strip-components=1 -C /tmp/posix
cd /tmp
ansible-galaxy collection build posix
ansible-galaxy collection install --offline --no-deps ./ansible-posix-*.tar.gz
rm -rf /tmp/posix /tmp/ansible-posix-*.tar.gz
