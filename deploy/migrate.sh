#!/bin/sh
# Runs DB migrations inside the migrate container.
# POSTGRES_* come from the container environment (env_file: backend/.env),
# so this script intentionally avoids docker-compose interpolation.
set -eu

: "${POSTGRES_USER:?POSTGRES_USER is not set (backend/.env)}"
: "${POSTGRES_PASSWORD:?POSTGRES_PASSWORD is not set (backend/.env)}"
: "${POSTGRES_DB:?POSTGRES_DB is not set (backend/.env)}"

exec migrate -path /migrations \
  -database "postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@postgresql:5432/${POSTGRES_DB}?sslmode=disable" \
  up
