#!/usr/bin/env bash
set -euo pipefail
cd /tmp
ssh-keygen -q -t ed25519 -N '' -f test
ssh-keygen -q -t ed25519 -N '' -f old
cp old.pub keys
ansible-playbook -i localhost, /src/deploy/iac/posix-test.yml
grep -Eq '^vm.swappiness[[:space:]]*=[[:space:]]*1$' sysctl.conf
grep -Eq '^/swapfile[[:space:]]+none[[:space:]]+swap[[:space:]]+sw' fstab
cmp test.pub keys
ansible-playbook -i localhost, /src/deploy/iac/posix-test.yml | grep 'changed=0 '
cp -R /src/deploy/ansible bad
cd bad
sed -i 's/ansible.posix.sysctl:/ansible.posix.no_such_module:/' roles/base/tasks/main.yml
if ansible-playbook site.yml --syntax-check > /tmp/errors 2>&1; then exit 1; fi
grep -F 'ansible.posix.no_such_module' /tmp/errors
# 语法合法但缺少任务名，确认 lint 仍能拦截。
cat > invalid.yml <<'YAML'
- name: Invalid example
  hosts: localhost
  tasks:
    - ansible.builtin.debug:
        msg: example
YAML
ansible-playbook invalid.yml --syntax-check
if ansible-lint --offline invalid.yml > /tmp/lint-errors 2>&1; then exit 1; fi
grep -F 'name[missing]' /tmp/lint-errors
