{{- define "ordos.labels" -}}
app.kubernetes.io/name: ordos
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
{{- end -}}
{{- define "ordos.selector" -}}
app.kubernetes.io/name: ordos
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
