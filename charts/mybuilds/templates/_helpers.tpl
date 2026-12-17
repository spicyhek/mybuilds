{{/* The chart name, or nameOverride. */}}
{{- define "mybuilds.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* The full name: the release name, with the chart name unless it is already in it. */}}
{{- define "mybuilds.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "mybuilds.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mybuilds.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "mybuilds.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "mybuilds.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "mybuilds.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "mybuilds.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
repository:tag@digest when both are set, repository@digest, or
repository:tag. A digest never gets the default tag: it may not be that
version.
*/}}
{{- define "mybuilds.imageRef" -}}
{{- if and .image.digest .image.tag }}
{{- printf "%s:%s@%s" .image.repository .image.tag .image.digest }}
{{- else if .image.digest }}
{{- printf "%s@%s" .image.repository .image.digest }}
{{- else }}
{{- printf "%s:%s" .image.repository (default .appVersion .image.tag) }}
{{- end }}
{{- end }}

{{- define "mybuilds.ingestSecret" -}}
{{- default (printf "%s-ingest" (include "mybuilds.fullname" .)) .Values.ingestSecret }}
{{- end }}

{{/* The ConfigMap holding services.json, or "" when there is no map. */}}
{{- define "mybuilds.servicesConfigMap" -}}
{{- if .Values.existingServicesConfigMap }}
{{- .Values.existingServicesConfigMap }}
{{- else if .Values.services }}
{{- printf "%s-services" (include "mybuilds.fullname" .) }}
{{- end }}
{{- end }}

{{/* The service map's JSON. */}}
{{- define "mybuilds.servicesJSON" -}}
{{- dict "services" .Values.services | toPrettyJson }}
{{- end }}

{{/* The namespaces the runtime watch reads, one per line, sorted. */}}
{{- define "mybuilds.watchNamespaces" -}}
{{- $namespaces := list }}
{{- range .Values.services }}
{{- if and .workload .workload.namespace }}
{{- $namespaces = append $namespaces .workload.namespace }}
{{- end }}
{{- end }}
{{- range .Values.runtimeWatch.extraNamespaces }}
{{- $namespaces = append $namespaces . }}
{{- end }}
{{- $namespaces | uniq | sortAlpha | join "\n" }}
{{- end }}

{{/* Validates values the schema cannot. */}}
{{- define "mybuilds.validate" -}}
{{- if and .Values.litestream.enabled (not .Values.persistence.enabled) }}
{{- fail "litestream.enabled needs persistence.enabled: Litestream replicates the database on the data volume" }}
{{- end }}
{{- if and .Values.litestream.enabled (empty .Values.litestream.config) }}
{{- fail "litestream.enabled needs litestream.config, the Litestream configuration" }}
{{- end }}
{{- if and .Values.sqs.enabled (empty .Values.sqs.existingSecret) }}
{{- fail "sqs.enabled needs sqs.existingSecret, the Secret with the queue URL and credentials" }}
{{- end }}
{{- $names := dict }}
{{- range .Values.services }}
{{- if hasKey $names .name }}
{{- fail (printf "services: %q is listed twice" .name) }}
{{- end }}
{{- $_ := set $names .name true }}
{{- end }}
{{- end }}

{{- define "mybuilds.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop:
    - ALL
{{- end }}

{{/* What the two Litestream containers share, after their args. */}}
{{- define "mybuilds.litestreamContainer" -}}
{{- with .Values.litestream.existingSecret }}
envFrom:
  - secretRef:
      name: {{ . }}
{{- end }}
volumeMounts:
  - name: data
    mountPath: /data
  - name: litestream-config
    mountPath: /etc/litestream
    readOnly: true
  - name: tmp
    mountPath: /tmp
securityContext:
  {{- include "mybuilds.containerSecurityContext" . | nindent 2 }}
{{- with .Values.litestream.resources }}
resources:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end }}
