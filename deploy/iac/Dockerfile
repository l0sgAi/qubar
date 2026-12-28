FROM python:3.13.18-slim-trixie@sha256:493c6c74ffc9a9c235ac232846b1fef2820e08dcdf3ac3218b31a9ca074ff66d AS python
FROM buildpack-deps:trixie-scm@sha256:1d32756e550eb036b3b91b0bf4c36679d8a60626e365a7ce1b1f951637d3014a AS runtime
COPY --from=python /usr/local/ /usr/local/
RUN ldconfig && python -c "import sqlite3, ssl, ctypes"

FROM runtime AS ansible
ENV PIP_NO_INDEX=1 PIP_DISABLE_PIP_VERSION_CHECK=1 ANSIBLE_COLLECTIONS_PATH=/opt/collections \
    ANSIBLE_COLLECTIONS_SCAN_SYS_PATH=false ANSIBLE_GALAXY_SERVER=https://galaxy.invalid \
    TF_CLI_CONFIG_FILE=/opt/terraform.rc CHECKPOINT_DISABLE=1 TF_INPUT=0 TF_IN_AUTOMATION=1
COPY requirements.lock requirements.yml /opt/
COPY install.sh /opt/
RUN --mount=type=bind,source=offline,target=/offline bash /opt/install.sh

FROM ansible AS toolchain
COPY terraform.rc /opt/
COPY tools/ /usr/local/bin/
COPY mirror/ /opt/mirror/
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.revision=$REVISION org.opencontainers.image.version=$VERSION
