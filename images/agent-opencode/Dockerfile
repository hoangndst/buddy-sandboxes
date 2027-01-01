ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG OPENCODE_VERSION=1.19.6

USER root
RUN mkdir -p /opt/opencode \
    && npm install --prefix /opt/opencode --omit=dev "opencode-ai@${OPENCODE_VERSION}" "@ai-sdk/openai-compatible" "@ai-sdk/openai" \
    && chown -R sandbox:sandbox /opt/opencode /home/sandbox

COPY images/agent-opencode/opencode-wrapper.sh /usr/local/bin/opencode
RUN chmod 0755 /usr/local/bin/opencode

COPY images/agent-opencode/harness.json /etc/buddy/harness.json
COPY images/agent-opencode/buddy-harness /usr/local/bin/buddy-harness
RUN mkdir -p /etc/buddy \
    && chmod 0644 /etc/buddy/harness.json \
    && chmod 0755 /usr/local/bin/buddy-harness

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/opencode"]
CMD ["--auto"]
