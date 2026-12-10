#!/usr/bin/env bash
# Create or renew a 24-hour kubeconfig for the scoped Lab 2 chat identity.
# The source administrator kubeconfig mints the token and supplies only the
# cluster endpoint and CA; its user credentials are excluded from the result.
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: $0 SOURCE_ADMIN_KUBECONFIG DESTINATION_KUBECONFIG" >&2
  exit 2
fi

readonly source_admin_kubeconfig="$1"
readonly destination_kubeconfig="$2"
readonly source_context="kind-alwayson-lab"
readonly repair_context="alwayson-lab-readonly"
readonly namespace="alwayson-lab"
readonly service_account="alwayson-chat-remediator"
readonly cluster_name="kind-alwayson-lab"
readonly temporary_user="${service_account}-$$"
readonly temporary_context="alwayson-lab-chat-remediator-$$"

if [[ ! -f "$source_admin_kubeconfig" ]]; then
  echo "Source kubeconfig does not exist: $source_admin_kubeconfig" >&2
  exit 1
fi

if [[ -e "$destination_kubeconfig" && "$source_admin_kubeconfig" -ef "$destination_kubeconfig" ]]; then
  echo "Destination must not replace the source kubeconfig" >&2
  exit 1
fi

readonly destination_dir="$(dirname "$destination_kubeconfig")"
if [[ ! -d "$destination_dir" ]]; then
  echo "Destination directory does not exist: $destination_dir" >&2
  exit 1
fi

umask 077
temporary_dir="$(mktemp -d)"
temporary_identity="$temporary_dir/identity.kubeconfig"
temporary_output="$(mktemp "$destination_dir/.alwayson-chat-remediator.XXXXXX")"
cleanup() {
  rm -rf "$temporary_dir"
  rm -f "$temporary_output"
}
trap cleanup EXIT

token="$(kubectl --kubeconfig="$source_admin_kubeconfig" --context="$source_context" --namespace="$namespace" create token "$service_account" --duration=24h)"
KUBECONFIG="$temporary_identity" kubectl config set-credentials "$temporary_user" --token="$token" >/dev/null
KUBECONFIG="$temporary_identity" kubectl config set-context "$temporary_context" --cluster="$cluster_name" --user="$temporary_user" --namespace="$namespace" >/dev/null
KUBECONFIG="$temporary_identity" kubectl config use-context "$temporary_context" >/dev/null

KUBECONFIG="$source_admin_kubeconfig:$temporary_identity" kubectl --context="$temporary_context" config view --raw --flatten --minify > "$temporary_output"
kubectl --kubeconfig="$temporary_output" config rename-context "$temporary_context" "$repair_context" >/dev/null
chmod 600 "$temporary_output"
mv -f "$temporary_output" "$destination_kubeconfig"

echo "Wrote a 24-hour $service_account kubeconfig to $destination_kubeconfig"
