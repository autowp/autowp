{{- define "autowp.goautowp.migrateContainer" -}}
- name: goautowp-migrate
  image: {{ include "autowp.goautowp.image" . }}
  imagePullPolicy: {{ .Values.goautowp.image.pullPolicy | quote }}
  args:
    - migrate-postgres
  {{- if .Values.rabbitmq.enabled }}
  env:
    {{- include "autowp.goautowp.rabbitmqEnv" . | nindent 4 }}
  {{- end }}
  volumeMounts:
    - mountPath: /config.yaml
      name: config
      subPath: config.yaml
      readOnly: true
    - mountPath: /tmp
      name: tmp
  securityContext:
    readOnlyRootFilesystem: true
    runAsNonRoot: true
    runAsUser: 101
    runAsGroup: 101
    allowPrivilegeEscalation: false
    seccompProfile:
      type: RuntimeDefault
  resources:
    limits:
      memory: 2Gi
      cpu: 2000m
    requests:
      memory: 256M
      cpu: 250m
{{- end -}}
