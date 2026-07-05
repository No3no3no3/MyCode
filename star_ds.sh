#!/usr/bin/env bash

set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"

unset MINI_CODE_MODEL_MODE

export MYCODE_PROVIDER="openai"
export OPENAI_MODEL="deepseek-v4-flash"
export OPENAI_BASE_URL="https://api.deepseek.com"
export OPENAI_API_KEY="这里换成DeepSeek API Key"

OPENAI_BASE_URL="${OPENAI_BASE_URL%/}"
OPENAI_BASE_URL="${OPENAI_BASE_URL%/v1}"
export OPENAI_BASE_URL

exec go run ./cmd/minicode "$@"