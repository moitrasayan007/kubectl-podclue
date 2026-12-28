#!/bin/sh
# Demonstrate a same-name replacement with synthetic data. No cluster required.
set -eu
plugin=$(command -v kubectl-podclue) || { echo "Install kubectl-podclue on PATH first." >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -f "$work/kubectl" "$work/before.snapshot.json"; rmdir "$work"' EXIT
cat > "$work/kubectl" <<'STUB'
#!/bin/sh
case "$*" in
  "get events "*) echo '{"items":[]}' ;;
  "get pod checkout "*)
    if [ "$PHASE" = before ]; then
      echo '{"kind":"Pod","metadata":{"namespace":"default","name":"checkout","uid":"first"},"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable","message":"No nodes match node affinity/selector."}]}}'
    else
      echo '{"kind":"Pod","metadata":{"namespace":"default","name":"checkout","uid":"second"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}'
    fi ;;
  *) exit 1 ;;
esac
STUB
chmod 700 "$work/kubectl"
export PATH="$work:$PATH"
export KUBECONFIG="$work/no-cluster"
echo '$ kubectl podclue checkout --save before.snapshot.json'
PHASE=before "$plugin" checkout --save "$work/before.snapshot.json"
echo
echo '$ kubectl podclue checkout --since before.snapshot.json'
PHASE=after "$plugin" checkout --since "$work/before.snapshot.json"
