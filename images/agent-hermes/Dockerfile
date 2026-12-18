ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

ARG HERMES_VERSION=0.23.6

USER root
RUN mkdir -p /opt/hermes \
    && uv venv /opt/hermes/venv \
    && uv pip install --python /opt/hermes/venv/bin/python "hermes-agent==${HERMES_VERSION}" \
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
