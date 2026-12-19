{{- define "imagePullSecret" }}
{{- with .Values.imageCredentials }}
{{- printf "{\"auths\":{\"%s\":{\"username\":\"%s\",\"password\":\"%s\",\"email\":\"%s\",\"auth\":\"%s\"}}}" .registry .username .password .email (printf "%s:%s" .username .password | b64enc) | b64enc }}
{{- end }}
{{- end }}

{{- define "localImagePullSecret" }}
{{- with .Values.localImageCredentials }}
{{- printf "{\"auths\":{\"%s\":{\"username\":\"%s\",\"password\":\"%s\",\"email\":\"%s\",\"auth\":\"%s\"}}}" .registry .username .password .email (printf "%s:%s" .username .password | b64enc) | b64enc }}
{{- end }}
{{- end }}

{{- define "autowp.imagePullSecrets" -}}
{{- include "cloudpirates.images.renderPullSecrets" (dict "images" (list .Values.frontend.image .Values.goautowp.image) "context" .) -}}
{{- end -}}

{{- define "autowp.frontend.image" -}}
{{ include "cloudpirates.image" (dict "image" .Values.frontend.image "global" .Values.global) }}
{{- end -}}

{{- define "autowp.frontend.assets.image" -}}
{{ include "cloudpirates.image" (dict "image" .Values.frontend.assets.image "global" .Values.global) }}
{{- end -}}

{{- define "autowp.goautowp.fullname" -}}
{{- printf "%s-goautowp" (include "cloudpirates.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.scheduler-daily.fullname" -}}
{{- printf "%s-scheduler-daily" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.pictures-clear-queue.fullname" -}}
{{- printf "%s-pictures-clear-queue" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.scheduler-hourly.fullname" -}}
{{- printf "%s-scheduler-hourly" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.scheduler-midnight.fullname" -}}
{{- printf "%s-scheduler-midnight" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.scheduler-generate-index-cache.fullname" -}}
{{- printf "%s-scheduler-generate-index-cache" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.serve.fullname" -}}
{{- printf "%s-serve" (include "autowp.goautowp.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.goautowp.image" -}}
{{ include "cloudpirates.image" (dict "image" .Values.goautowp.image "global" .Values.global) }}
{{- end -}}

{{- define "autowp.static.fullname" -}}
{{- printf "%s-static" (include "cloudpirates.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "autowp.static.image" -}}
{{ include "cloudpirates.image" (dict "image" .Values.static.image "global" .Values.global) }}
{{- end -}}

{{/*
Shared egress rules for the workload NetworkPolicies. Only rendered when
networkPolicy.egress.enabled - see templates/networkpolicy.yaml.
*/}}
{{- define "autowp.networkPolicy.commonEgress" -}}
{{- $np := .Values.networkPolicy -}}
# DNS to any namespace (kube-dns / CoreDNS).
- to:
    - namespaceSelector: {}
  ports:
    - port: 53
      protocol: UDP
    - port: 53
      protocol: TCP
{{- if $np.allowSameNamespace }}
# In-namespace dependencies pulled in as subcharts (valkey, rabbitmq) and anything else co-located.
- to:
    - podSelector: {}
{{- end }}
{{- if $np.egress.allowAll }}
# Escape hatch: everything else (external Postgres, Keycloak, S3, SMTP, Telegram, ...).
- {}
{{- end }}
{{- range $np.egress.extraRules }}
- to:
    - ipBlock:
        cidr: {{ .cidr | quote }}
  {{- with .ports }}
  ports:
    {{- range . }}
    - port: {{ .port }}
      protocol: {{ .protocol | default "TCP" }}
    {{- end }}
  {{- end }}
{{- end }}
{{- end -}}

{{- define "autowp.goautowp.postgresDSN" -}}
{{- $user := .Values.traffic.postgres.username | urlquery | replace "+" "%20" -}}
{{- $password := .Values.traffic.postgres.password | urlquery | replace "+" "%20" -}}
{{- printf "postgres://%s:%s@%s:%v/traffic?sslmode=disable" $user $password .Values.postgres.hostname .Values.postgres.port -}}
{{- end -}}

{{- define "autowp.goautowp.rabbitmqEnv" -}}
- name: RABBITMQ_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "rabbitmq.secretName" .Subcharts.rabbitmq | quote }}
      key: {{ include "rabbitmq.secretPasswordKey" .Subcharts.rabbitmq | quote }}
{{- end }}
