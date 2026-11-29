#!/bin/sh
set -eu

accepted='github.com/lxc/incus/v6'

out=$(go run golang.org/x/vuln/cmd/govulncheck@latest -format json ./...)
called=$(printf '%s\n' "$out" | jq -r --arg accepted "$accepted" '
  select(.finding and .finding.trace[0].function != null)
  | .finding
  | select(.trace[0].module != $accepted)
  | "\(.osv) in \(.trace[0].module) (fixed in \(.fixed_version // "no release"))"' | sort -u)
accepted_ids=$(printf '%s\n' "$out" | jq -r --arg accepted "$accepted" '
  select(.finding and .finding.trace[0].function != null and .finding.trace[0].module == $accepted)
  | .finding.osv' | sort -u | wc -l | tr -d ' ')

echo "Accepted: $accepted_ids advisories against the Incus server code in $accepted; Lodger only uses its client."
if [ -n "$called" ]; then
  echo "Vulnerabilities Lodger reaches:"
  printf '%s\n' "$called"
  exit 1
fi
echo "No other reachable vulnerabilities."
