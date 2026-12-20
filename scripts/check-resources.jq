# Run once per Helm render. Versions of the same API group share resource names.
def resources:
  if .kind == "List" then .items[] | resources else . end;

def identity:
  (.apiVersion | split("/") | if length == 1 then "core" else .[0] end) as $group |
  (.metadata.namespace | if . == null or . == "" then $namespace else . end) as $ns |
  [$group, .kind, $ns, .metadata.name];

[.[] | select(. != null) | resources | select(.metadata.name != null) | identity] as $keys |
($keys | group_by(.) | map(select(length > 1) | .[0] | join("/"))) as $duplicates |
if ($keys | length) == 0 then error("No named Kubernetes resources")
elif ($duplicates | length) > 0 then error("Duplicate Kubernetes resources: " + ($duplicates | join(", ")))
else "Checked \($keys | length) unique Kubernetes resources"
end
