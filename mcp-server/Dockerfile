FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

WORKDIR /srv

COPY pyproject.toml ./
COPY app ./app

RUN pip install --no-cache-dir -e . \
    && useradd -m -u 10001 appuser \
    && chown -R appuser:appuser /srv

USER appuser

EXPOSE 8001

# Respect $PORT from compose (defaults to 8001 to match app/config.py).
CMD ["sh", "-c", "uvicorn app.main:app --host 0.0.0.0 --port ${PORT:-8001}"]
