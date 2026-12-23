# syntax=docker/dockerfile:1.7
# Dev-Box: a Debian machine for the terminal, installed from the app catalog
# (catalog/apps/dev-box). Prepared for Claude Code, which is not part of the
# image: the container installs it on its first start with the vendor's own
# installer. The GateControl agent is part of it (proprietary, CallMeTechie).
# Build context is the root of the repository.

# The agent in a fixed version, checked against its SHA-256 (SHA256SUMS of the release).
FROM scratch AS agent-amd64
ADD --checksum=sha256:6e63a8d9cb4a92a0a47649c5777999e6536e416bebdc8929cf0994f3769fad44 \
    https://github.com/CallMeTechie/gatecontrol-linux-agent/releases/download/v1.1.0/gatecontrol-agent_1.1.0-1_amd64.deb /agent.deb
FROM scratch AS agent-arm64
ADD --checksum=sha256:385eef6d4384db1e042b4eadddb13aecf8c0b6f89086f1ef7c8c7470f3ea7ae0 \
    https://github.com/CallMeTechie/gatecontrol-linux-agent/releases/download/v1.1.0/gatecontrol-agent_1.1.0-1_arm64.deb /agent.deb
ARG TARGETARCH
FROM agent-${TARGETARCH} AS agent

FROM node:26-trixie-slim AS node

FROM debian:trixie-slim
ARG VERSION=0.12.0
LABEL org.opencontainers.image.title="CON10ER Dev-Box" \
      org.opencontainers.image.description="Debian for development in the terminal, with the GateControl agent." \
      org.opencontainers.image.source="https://github.com/CallMeTechie/CON10ER" \
      org.opencontainers.image.version="${VERSION}"

# Fixed ids: the volumes outlive the image. The group lets dev ask the agent
# for its state and its code without sudo.
RUN groupadd --gid 900 gatecontrol \
 && useradd --uid 900 --gid gatecontrol --home-dir /var/lib/gatecontrol-agent --no-create-home --shell /usr/sbin/nologin gatecontrol \
 && groupadd --gid 1000 dev && useradd --uid 1000 --gid dev --groups gatecontrol --shell /bin/bash --no-create-home dev

# GitHub CLI comes from its own package source: Debian's version is too old for GitHub's API.
RUN --mount=type=bind,from=agent,target=/mnt/agent \
    set -eux; export DEBIAN_FRONTEND=noninteractive; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      bash-completion build-essential ca-certificates curl file git gnupg iproute2 iputils-ping jq less locales \
      nano nftables openssh-client openssh-server patch procps python3 python3-pip python3-venv ripgrep rsync sudo \
      systemd-standalone-sysusers tini tmux tzdata unzip vim-tiny wireguard-tools xz-utils zip zstd; \
    curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /usr/share/keyrings/githubcli.gpg; \
    chmod 644 /usr/share/keyrings/githubcli.gpg; \
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli.gpg] https://cli.github.com/packages stable main" \
      >/etc/apt/sources.list.d/github-cli.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends gh /mnt/agent/agent.deb; \
    printf 'de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n' >/etc/locale.gen; locale-gen; \
    rm -rf /etc/ssh/ssh_host_* /var/lib/apt/lists/* /var/cache/apt/*.bin /var/log/*.log /var/log/apt

# Node.js LTS of the official image, for every architecture and without another package source.
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules

COPY images/dev-box/rootfs/ /
RUN set -eux; \
    ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm; \
    ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx; \
    chmod 755 /usr/local/sbin/dev-box-init /usr/local/bin/gatecontrol-connect; \
    chmod 440 /etc/sudoers.d/dev-box; visudo -c; \
    echo '. /usr/local/lib/dev-box/welcome.sh' >>/etc/bash.bashrc; \
    # What the agent keeps lives in one volume, in the places it expects.
    rm -rf /etc/gatecontrol-agent /var/lib/gatecontrol-agent; \
    ln -s /var/lib/dev-box/agent-etc /etc/gatecontrol-agent; \
    ln -s /var/lib/dev-box/agent /var/lib/gatecontrol-agent; \
    install -d -m 755 /var/lib/dev-box; \
    cp -r /etc/skel /home/dev; mkdir /home/dev/projects; chown -R dev:dev /home/dev; chmod 750 /home/dev; \
    node --version; npm --version; gh --version; gatecontrol-agent --version

# `docker exec` and the terminal of CON10ER start as dev in ~/projects. The
# start process needs root (sshd, the agent's account) and gets it from sudo.
USER dev
WORKDIR /home/dev/projects
ENV LANG=en_US.UTF-8 PATH=/home/dev/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
VOLUME ["/home/dev", "/var/lib/dev-box"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD [ $(($(date +%s) - $(stat -c %Y /run/dev-box/alive))) -lt 30 ]
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/bin/sudo", "-n", "/usr/local/sbin/dev-box-init"]
