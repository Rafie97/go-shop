#!/usr/bin/env bash
# Container checks: the Docker image with Compose, the HTTPS setup with
# Caddy's test certificates, and the NixOS module when KVM is available.
set -euo pipefail
cd "$(dirname "$0")"

bash image.sh
bash https.sh
bash nixos.sh
