{{/*
Expand the name of the chart.
*/}}
{{- define "buddy-sandboxes.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "buddy-sandboxes.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Standard Helm chart label.
*/}}
{{- define "buddy-sandboxes.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels added to all chart resources.
Note: Pod templates for buddy-api, buddy-egress-gateway, and
buddy-connector-gateway keep fixed app.kubernetes.io/name labels so
controller-generated tenant NetworkPolicies continue to match them.
*/}}
{{- define "buddy-sandboxes.commonLabels" -}}
helm.sh/chart: {{ include "buddy-sandboxes.chart" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: buddy-sandboxes
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Resolve a container image reference with optional global.imageRegistry.
Expects dict: "image" (.Values.<component>.image), "global" (.Values.global), "appVersion" (.Chart.AppVersion).
*/}}
{{- define "buddy-sandboxes.image" -}}
{{- $repo := .image.repository -}}
{{- if .global.imageRegistry -}}
{{- $parts := splitList "/" $repo -}}
{{- $first := first $parts -}}
{{- if and (gt (len $parts) 1) (or (contains "." $first) (contains ":" $first) (eq $first "localhost")) -}}
{{- $repo = printf "%s/%s" (trimSuffix "/" .global.imageRegistry) (join "/" (rest $parts)) -}}
{{- else -}}
{{- $repo = printf "%s/%s" (trimSuffix "/" .global.imageRegistry) $repo -}}
{{- end -}}
{{- end -}}
{{- $tag := default .appVersion .image.tag -}}
{{- printf "%s:%s" $repo $tag -}}
{{- end -}}

{{/*
Component resource names.
*/}}
{{- define "buddy-sandboxes.controllerManagerName" -}}
{{- printf "%s-controller-manager" (include "buddy-sandboxes.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "buddy-sandboxes.egressGatewayName" -}}
{{- printf "%s-egress-gateway" (include "buddy-sandboxes.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "buddy-sandboxes.connectorGatewayName" -}}
{{- printf "%s-connector-gateway" (include "buddy-sandboxes.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "buddy-sandboxes.apiName" -}}
{{- printf "%s-api" (include "buddy-sandboxes.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "buddy-sandboxes.postgresName" -}}
{{- printf "%s-postgres" (include "buddy-sandboxes.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Resolved internal service addresses.
*/}}
{{- define "buddy-sandboxes.egressGatewayAddr" -}}
{{- printf "%s.%s.svc.cluster.local:%v" (include "buddy-sandboxes.egressGatewayName" .) .Release.Namespace .Values.egressGateway.service.port -}}
{{- end -}}

{{- define "buddy-sandboxes.apiInternalURL" -}}
{{- printf "http://%s.%s.svc:%v" (include "buddy-sandboxes.apiName" .) .Release.Namespace .Values.api.service.port -}}
{{- end -}}

{{- define "buddy-sandboxes.platformMCPURL" -}}
{{- printf "http://%s.%s.svc:%v/mcp" (include "buddy-sandboxes.apiName" .) .Release.Namespace .Values.api.service.platformMCPPort -}}
{{- end -}}

{{- define "buddy-sandboxes.connectorGatewayURL" -}}
{{- printf "http://%s.%s.svc:%v" (include "buddy-sandboxes.connectorGatewayName" .) .Release.Namespace .Values.connectorGateway.service.port -}}
{{- end -}}

{{/*
Required secret name helpers (fail fast instead of committing or rotating secrets).
*/}}
{{- define "buddy-sandboxes.egressHmacSecret" -}}
{{- required "secrets.egressHmac.existingSecret is required" .Values.secrets.egressHmac.existingSecret -}}
{{- end -}}

{{- define "buddy-sandboxes.encryptionKeysSecret" -}}
{{- required "secrets.encryptionKeys.existingSecret is required" .Values.secrets.encryptionKeys.existingSecret -}}
{{- end -}}

{{- define "buddy-sandboxes.databaseSecret" -}}
{{- required "database.existingSecret is required (Secret with database URL key)" .Values.database.existingSecret -}}
{{- end -}}
