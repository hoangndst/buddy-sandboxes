ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

# Headless Linux containers have no desktop OS keyring; credentials rely on
# persisted $HOME (v2 PVC subPath) or Google Cloud ADC (AGY_ADC_AUTH=true).
# Skills sync into /home/sandbox/.agents/skills/.
# Move the installed binary into /opt/antigravity/bin so mounting a persistent
# PVC at /home/sandbox never shadows the binary.
ENV AGY_CLI_DISABLE_AUTO_UPDATE=true
USER root
RUN mkdir -p /opt/antigravity/bin /home/sandbox/.local/bin /home/sandbox/.agents/skills \
    && chown -R sandbox:sandbox /opt/antigravity /home/sandbox

USER sandbox
RUN set -eu \
    && curl -fsSL https://antigravity.google/cli/install.sh | bash \
    && AGY_BIN="$(command -v agy || true)" \
    && if [ -z "$AGY_BIN" ] && [ -x /home/sandbox/.local/bin/agy ]; then AGY_BIN=/home/sandbox/.local/bin/agy; fi \
    && test -n "$AGY_BIN" \
    && mv "$AGY_BIN" /opt/antigravity/bin/agy \
    && test -x /opt/antigravity/bin/agy

USER root
COPY images/agent-antigravity/agy-wrapper.sh /usr/local/bin/agy
RUN chmod 0755 /usr/local/bin/agy

COPY images/agent-antigravity/harness.json /etc/buddy/harness.json
COPY images/agent-antigravity/buddy-harness /usr/local/bin/buddy-harness
RUN mkdir -p /etc/buddy \
    && chmod 0644 /etc/buddy/harness.json \
    && chmod 0755 /usr/local/bin/buddy-harness

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/agy"]
CMD ["--help"]
