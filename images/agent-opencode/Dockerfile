ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG OPENCODE_VERSION=1.19.6

USER root
RUN mkdir -p /opt/opencode \
    && npm install --prefix /opt/opencode --omit=dev "opencode-ai@${OPENCODE_VERSION}" "@ai-sdk/openai-compatible" \
    && chown -R sandbox:sandbox /opt/opencode /home/sandbox

COPY images/agent-opencode/opencode-wrapper.sh /usr/local/bin/opencode
COPY images/agent-opencode/run.sh /etc/buddy/agent/run.sh
RUN chmod 0755 /usr/local/bin/opencode /etc/buddy/agent/run.sh

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/opencode"]
CMD ["--auto"]
