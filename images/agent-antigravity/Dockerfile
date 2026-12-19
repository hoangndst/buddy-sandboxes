ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

# Headless Linux containers have no desktop OS keyring; credentials rely on
# persisted $HOME (v2 PVC subPath) or supported API key / headless auth flows.
# Skills sync into /home/sandbox/.agents/skills/.
ARG AGY_VERSION=latest

USER root
RUN mkdir -p /opt/antigravity /home/sandbox/.agents/skills \
    && chown -R sandbox:sandbox /opt/antigravity /home/sandbox

COPY images/agent-antigravity/agy-wrapper.sh /usr/local/bin/agy
RUN chmod 0755 /usr/local/bin/agy

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/agy"]
CMD ["--help"]
