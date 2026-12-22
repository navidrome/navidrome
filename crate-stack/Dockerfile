FROM python:3.12-slim
RUN pip install --no-cache-dir beets==2.3.1
WORKDIR /srv
RUN mkdir /state && chmod 1777 /state
ENV HOME=/state PYTHONUNBUFFERED=1
COPY bridge.py importer.py beets.yaml ./
USER 1000:1000
