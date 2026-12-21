#!/usr/bin/env bash
# NixOS checks: nix flake check and a VM test that logs in through nginx, in a
# nixos/nix container. It needs /dev/kvm; without it the checks are skipped
# with a clear message.
set -euo pipefail
cd "$(dirname "$0")/../.."
here="$(pwd -W 2>/dev/null || pwd)"

step() { printf '\n== %s\n' "$*"; }

if [ ! -e /dev/kvm ]; then
	step "NixOS checks skipped: this machine has no /dev/kvm"
	exit 0
fi

args=(--rm --device /dev/kvm -v "$here:/src" -w /src
	-e NIX_CONFIG="experimental-features = nix-command flakes")
if [ -e /dev/net/tun ]; then
	args+=(--device /dev/net/tun)
fi

step "Running nix flake check and the NixOS VM test"
MSYS_NO_PATHCONV=1 docker run "${args[@]}" nixos/nix \
	nix flake check "path:/src" -L

step "NixOS checks passed"
