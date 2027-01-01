ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG HERMES_VERSION=1.1.2
ARG HERMES_REVISION=d8778557d325ba4ad5c7da02ec9717c7e7b72e66

USER root
ENV UV_PYTHON_INSTALL_DIR=/opt/hermes/python
# browser-harness pins Pillow 12.3 while Hermes requires Pillow 13.
RUN mkdir -p /opt/hermes \
    && uv venv /opt/hermes/bootstrap \
    && uv pip install --python /opt/hermes/bootstrap/bin/python uv==0.14.0 \
    && /opt/hermes/bootstrap/bin/uv python install 3.14.11 \
    && /opt/hermes/bootstrap/bin/uv venv --python 3.14.11 /opt/hermes/venv \
    && curl -fsSL --retry 5 --retry-max-time 180 --connect-timeout 15 \
       -o /tmp/hermes-agent.tar.gz "https://github.com/NousResearch/hermes-agent/archive/${HERMES_REVISION}.tar.gz" \
    && tar -xzf /tmp/hermes-agent.tar.gz --strip-components=1 -C /opt/hermes \
    && rm /tmp/hermes-agent.tar.gz \
    && printf 'pillow==13.0.0\n' > /opt/hermes/dependency-overrides.txt \
    && /opt/hermes/bootstrap/bin/uv pip install --python /opt/hermes/venv/bin/python \
       --override /opt/hermes/dependency-overrides.txt pyyaml -e '/opt/hermes[acp,mcp]' \
    && PYTHONPATH=/opt/hermes /opt/hermes/venv/bin/python -c "import mcp; from mcp import ClientSession; from tools.mcp import connection as c; assert c._MCP_AVAILABLE, 'mcp SDK unavailable in hermes'" \
    && chown -R sandbox:sandbox /opt/hermes /home/sandbox

COPY images/agent-hermes/config.yaml /etc/buddy/hermes/config.yaml
COPY images/agent-hermes/hermes-wrapper.sh /usr/local/bin/hermes
RUN chmod 0644 /etc/buddy/hermes/config.yaml && chmod 0755 /usr/local/bin/hermes

COPY images/agent-hermes/harness.json /etc/buddy/harness.json
COPY images/agent-hermes/buddy-harness /usr/local/bin/buddy-harness
RUN mkdir -p /etc/buddy \
    && chmod 0644 /etc/buddy/harness.json \
    && chmod 0755 /usr/local/bin/buddy-harness

USER sandbox
WORKDIR /workspace
ENV HERMES_DISABLE_LAZY_INSTALLS=1

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/hermes"]
CMD ["--yolo"]

