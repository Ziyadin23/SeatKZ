#!/usr/bin/env bash
# Asks the server to deploy a commit and waits for the answer:
#   send-deploy.sh <commit>
# Needs AWS credentials and AWS_INSTANCE_ID. Used by .github/workflows/deploy.yml.
set -euo pipefail

version=${1:?usage: send-deploy.sh <commit>}
: "${AWS_INSTANCE_ID:?set the repository variable AWS_INSTANCE_ID}"
[[ $version =~ ^[0-9a-f]{40}$ ]] || {
  echo "not a full commit id: $version" >&2
  exit 1
}

command_id=$(aws ssm send-command --document-name seatkz-deploy \
  --instance-ids "$AWS_INSTANCE_ID" --parameters "version=$version" \
  --query Command.CommandId --output text)
echo "Deploying $version, command $command_id"

invocation() {
  aws ssm get-command-invocation --command-id "$command_id" --instance-id "$AWS_INSTANCE_ID" \
    --query "$1" --output text
}

# Longer than the document's own 15 minutes.
for _ in $(seq 1 "${POLLS:-240}"); do
  sleep "${POLL_SECONDS:-5}"
  # Just after sending, AWS may not know about the invocation yet.
  status=$(invocation Status 2>/dev/null) || continue
  case $status in
    Pending | InProgress | Delayed) continue ;;
  esac
  invocation StandardOutputContent
  invocation StandardErrorContent
  echo "Result: $status"
  [[ $status == Success ]]
  exit
done
echo "No answer from the server in time. Check the command in Systems Manager." >&2
exit 1
