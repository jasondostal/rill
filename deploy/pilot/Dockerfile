# Build with deploy/pilot/build.sh. The context contains only runtime files.
FROM python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64
RUN groupadd --gid 1000 rill && useradd --no-log-init --uid 1000 --gid 1000 -m -d /app rill
RUN mkdir -p /var/lib/rill && chown rill:rill /var/lib/rill
COPY packages/ /usr/local/lib/python3.12/site-packages/
COPY models/ /opt/recall/models/
COPY evidence/ /opt/recall/evidence/
ENV RILL_LOCAL_PYTHON=/usr/local/bin/python RILL_LOCAL_RECALL_DIR=/opt/recall \
    PYTHONDONTWRITEBYTECODE=1
WORKDIR /opt/recall
USER rill
RUN python -B -c "from evidence.worker import MiniLM, Path; MiniLM(Path('models'))"
COPY --chmod=0555 rill /usr/local/bin/rill
WORKDIR /app
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --retries=3 CMD ["python", "-c", "import os, urllib.request as h; h.build_opener(h.ProxyHandler({})).open('http://127.0.0.1:'+os.getenv('RILL_PORT','8080')+'/health', timeout=2).close()"]
ENTRYPOINT ["rill"]
CMD ["serve"]
