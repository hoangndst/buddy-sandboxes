ARG BASE_IMAGE=buddy-sandboxes-base:local
FROM ${BASE_IMAGE}

# Headless Linux containers have no desktop OS keyring; credentials rely on
# persisted $HOME (v2 PVC subPath) or Google Cloud ADC (AGY_ADC_AUTH=true).
# Skills sync into /home/sandbox/.agents/skills/.
# Move the installed binary into /opt/antigravity/bin so mounting a persistent
# PVC at /home/sandbox never shadows the binary.
USER root
RUN mkdir -p /opt/antigravity/bin /home/sandbox/.local/bin /home/sandbox/.agents/skills \
    && chown -R sandbox:sandbox /opt/antigravity /home/sandbox

USER sandbox
RUN curl -fsSL https://antigravity.google/cli/install.sh | bash \
    && if [ -x /home/sandbox/.local/bin/agy ]; then mv /home/sandbox/.local/bin/agy /opt/antigravity/bin/agy; fi

USER root
COPY images/agent-antigravity/agy-wrapper.sh /usr/local/bin/agy
RUN chmod 0755 /usr/local/bin/agy

USER sandbox
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "-g", "-s", "--", "/usr/local/bin/agy"]
CMD ["--help"]
