ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG CLAUDE_VERSION=2.1.346

USER root
RUN mkdir -p /opt/claude \
    && npm install --prefix /opt/claude --omit=dev "@anthropic-ai/claude-code@${CLAUDE_VERSION}" \
    && chown -R sandbox:sandbox /opt/claude

COPY images/agent-claude/claude-wrapper.sh /usr/local/bin/claude
RUN chmod 0755 /usr/local/bin/claude

# harness.json uses protocol "native" until upstream ships a stable ACP server.
COPY images/agent-claude/harness.json /etc/buddy/harness.json
COPY images/agent-claude/buddy-harness /usr/local/bin/buddy-harness
RUN mkdir -p /etc/buddy \
    && chmod 0644 /etc/buddy/harness.json \
    && chmod 0755 /usr/local/bin/buddy-harness

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/claude"]
CMD ["--dangerously-skip-permissions"]
