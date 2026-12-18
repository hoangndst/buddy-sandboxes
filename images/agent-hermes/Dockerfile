ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG HERMES_VERSION=0.23.6
ARG HERMES_REVISION=a6d60eda2aa6d0bf59189a79647ca8e35600a141

USER root
ENV UV_PYTHON_INSTALL_DIR=/opt/hermes/python
# browser-harness pins Pillow 12.3 while Hermes requires Pillow 13.
RUN mkdir -p /opt/hermes \
    && uv venv /opt/hermes/bootstrap \
    && uv pip install --python /opt/hermes/bootstrap/bin/python uv==0.14.0 \
    && /opt/hermes/bootstrap/bin/uv python install 3.14.11 \
    && /opt/hermes/bootstrap/bin/uv venv --python 3.14.11 /opt/hermes/venv \
    && curl -fsSL --retry 5 --retry-max-time 180 --connect-timeout 15 \
       -o /tmp/hermes-agent.tar.gz "https://codeload.github.com/NousResearch/hermes-agent/tar.gz/${HERMES_REVISION}" \
    && tar -xzf /tmp/hermes-agent.tar.gz --strip-components=1 -C /opt/hermes \
    && rm /tmp/hermes-agent.tar.gz \
    && printf 'pillow==13.0.0\n' > /opt/hermes/dependency-overrides.txt \
    && /opt/hermes/bootstrap/bin/uv pip install --python /opt/hermes/venv/bin/python \
       --override /opt/hermes/dependency-overrides.txt -e /opt/hermes \
    && chown -R sandbox:sandbox /opt/hermes /home/sandbox

COPY images/agent-hermes/hermes-wrapper.sh /usr/local/bin/hermes
COPY images/agent-hermes/run.sh /etc/buddy/agent/run.sh
RUN chmod 0755 /usr/local/bin/hermes /etc/buddy/agent/run.sh

USER sandbox
WORKDIR /workspace
ENV HERMES_DISABLE_LAZY_INSTALLS=1

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/hermes"]
CMD ["--yolo"]

COPY --chmod=0755 images/agent-hermes/stream_adapter.py /etc/buddy/agent/stream_adapter.py
