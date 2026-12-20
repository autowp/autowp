{{- define "autowp.goautowp.indexCachePodSpec" -}}
{{- include "autowp.imagePullSecrets" (dict "context" . "images" (list .Values.goautowp.image)) | trim }}
# Nothing in these containers talks to the Kubernetes API, so the token is only an
# unnecessary credential sitting in the filesystem.
automountServiceAccountToken: false
volumes:
  - secret:
      defaultMode: 420
      secretName: {{ include "autowp.goautowp.fullname" . | quote }}
    name: config
  - name: tmp
    emptyDir: {}
containers:
  - name: goautowp-scheduler-generate-index-cache
    image: {{ include "autowp.goautowp.image" . }}
    imagePullPolicy: {{ .Values.goautowp.image.pullPolicy | quote }}
    args:
      - scheduler-generate-index-cache
      - "--loglevel=info"
    {{- if .Values.rabbitmq.enabled }}
    env:
      {{- include "autowp.goautowp.rabbitmqEnv" . | nindent 6 }}
    {{- end }}
    volumeMounts:
      - mountPath: /config.yaml
        name: config
        subPath: config.yaml
        readOnly: true
      - mountPath: /tmp
        name: tmp
    resources:
      limits:
        memory: 5Gi
        cpu: 4000m
      requests:
        memory: 10M
        cpu: 50m
    securityContext:
      readOnlyRootFilesystem: true
      runAsNonRoot: true
      runAsUser: 101
      runAsGroup: 101
      allowPrivilegeEscalation: false
      seccompProfile:
        type: RuntimeDefault
restartPolicy: OnFailure
securityContext:
  runAsNonRoot: true
  fsGroup: 101
  runAsUser: 101
  runAsGroup: 101
  seccompProfile:
    type: RuntimeDefault
{{- end -}}
