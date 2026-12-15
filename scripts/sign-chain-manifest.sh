#!/usr/bin/env bash
# Signs a chain release manifest (<net>/latest.json) before it is published.
#
#   scripts/sign-chain-manifest.sh <testnet|mainnet> <path/to/latest.json>
#
# Writes <path/to/latest.json>.sig (one line of base64) next to the file and
# checks it against the pinned public key before returning. It uploads
# nothing: the publisher puts latest.json and latest.json.sig on the host
# together, signing after the manifest is written and before it is mirrored.
#
# Key: Secrets Manager qore/release/chain-manifest-ed25519 (base64 32-byte
# seed). It is NOT the light node release key. The pinned public key comes from
# QORE_CHAIN_MANIFEST_PUBKEY (base64); without it the script refuses to sign,
# so a wrong secret is never published.
#
# Signed message: "qorechain-chain-manifest-v1\n<net>\n" + the exact bytes of
# latest.json. The file's "network" and "chainId" must match <net>.
set -euo pipefail

NET=${1:?network: testnet or mainnet}
FILE=${2:?path to latest.json}
case "$NET" in testnet|mainnet) ;; *) echo "network must be testnet or mainnet" >&2; exit 1 ;; esac
[ -s "$FILE" ] || { echo "no manifest at $FILE" >&2; exit 1; }
PUB=${QORE_CHAIN_MANIFEST_PUBKEY:?set QORE_CHAIN_MANIFEST_PUBKEY to the pinned public key (base64)}

PROFILE=${AWS_PROFILE:-qorechain-new}
SECRET=${QORE_CHAIN_MANIFEST_SECRET_ID:-qore/release/chain-manifest-ed25519}
REPO=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

( cd "$REPO" && go build -o "$TMP/release-sign" ./tools/release-sign )
if [ -n "${QORE_CHAIN_MANIFEST_SIGNING_KEY:-}" ]; then
  SEED=$QORE_CHAIN_MANIFEST_SIGNING_KEY # tests and dry runs only
else
  SEED=$(aws --profile "$PROFILE" --region us-east-1 secretsmanager get-secret-value \
    --secret-id "$SECRET" --query SecretString --output text)
fi
QORE_CHAIN_MANIFEST_SIGNING_KEY=$SEED "$TMP/release-sign" manifest-sign "$NET" "$FILE" > "$TMP/latest.json.sig"
"$TMP/release-sign" manifest-verify "$NET" "$FILE" "$TMP/latest.json.sig" "$PUB"
install -m 0644 "$TMP/latest.json.sig" "$FILE.sig"
echo "signed: $FILE.sig"
