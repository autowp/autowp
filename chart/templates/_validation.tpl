{{/* Parse the ordered duration components accepted by the PodMonitor CRD. */}}
{{- define "autowp.monitorMilliseconds" -}}
{{- $units := dict "y" 31536000000 "w" 604800000 "d" 86400000 "h" 3600000 "m" 60000 "s" 1000 "ms" 1 -}}
{{- $total := 0 -}}
{{- range regexFindAll "[0-9]+(ms|[ywdhms])" . -1 -}}
  {{- $digits := regexFind "[0-9]+" . -}}
  {{- $factor := index $units (trimPrefix $digits .) -}}
  {{- $value := atoi $digits -}}
  {{- /* Prometheus stores durations in signed 64-bit nanoseconds. */ -}}
  {{- if gt (int64 $value) (div (sub 9223372036854 $total) $factor) -}}
    {{- fail "goautowp.podMonitor duration is too large" -}}
  {{- end -}}
  {{- $total = add $total (mul $value $factor) -}}
{{- end -}}
{{- if le (int64 $total) 0 -}}
  {{- fail "goautowp.podMonitor durations must be positive or empty" -}}
{{- end -}}
{{- $total -}}
{{- end -}}

{{- define "autowp.validateValues" -}}
{{- $pool := .Values.goautowp.postgresPool -}}
{{- if and (gt (int64 $pool.maxOpenConns) 0) (gt (int64 $pool.maxIdleConns) (int64 $pool.maxOpenConns)) -}}
  {{- fail "goautowp.postgresPool.maxIdleConns cannot exceed a positive maxOpenConns" -}}
{{- end -}}
{{- $monitor := .Values.goautowp.podMonitor -}}
{{- $interval := 0 -}}
{{- with $monitor.interval -}}
  {{- $interval = include "autowp.monitorMilliseconds" . | int64 -}}
{{- end -}}
{{- with $monitor.scrapeTimeout -}}
  {{- $timeout := include "autowp.monitorMilliseconds" . | int64 -}}
  {{- if and $interval (gt $timeout $interval) -}}
    {{- fail "goautowp.podMonitor.scrapeTimeout cannot exceed interval" -}}
  {{- end -}}
{{- end -}}
{{- $codes := dict -}}
{{- range .Values.languages -}}
  {{- if hasKey $codes .code -}}
    {{- fail "languages contains a duplicate code" -}}
  {{- end -}}
  {{- $_ := set $codes .code true -}}
{{- end -}}
{{- end -}}
