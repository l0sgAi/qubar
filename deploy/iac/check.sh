#!/usr/bin/env bash
# 只在 --network none 的一次性容器内运行。源目录只读，缓存与状态只写临时目录。
set -euo pipefail
cd /src
python deploy/iac/versions.py
pip check
mkdir -p /tmp/check/deploy
cp -R deploy/ansible /tmp/check/deploy/
(
  cd /tmp/check/deploy/ansible
  ansible-playbook site.yml --syntax-check
  ansible-lint --offline site.yml
)
if [[ ${1:-} == ansible ]]; then exit 0; fi

python deploy/iac/rehearse.py
ssh -V
cloudflared --version
jq --version
docker-compose version
shellcheck --version
terraform fmt -check -recursive deploy/terraform
for d in bootstrap prod; do
  export TF_DATA_DIR="/tmp/tf-$d"
  terraform -chdir="deploy/terraform/$d" init -backend=false -input=false -lockfile=readonly
  terraform -chdir="deploy/terraform/$d" validate
done
ES_IMAGE=x CONNECT_IMAGE=x PG_SUPERUSER_PASSWORD=x REDIS_PASSWORD=x \
  docker-compose -f deploy/compose/middleware/compose.yml config -q
QUBAR_IMAGE=x PG_APP_PASSWORD=x REDIS_PASSWORD=x \
  docker-compose -f deploy/compose/app/compose.yml config -q
shellcheck deploy/scripts/*.sh scripts/*.sh deploy/iac/*.sh
