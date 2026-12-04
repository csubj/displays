{{- define "displays.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "displays.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "displays.labels" -}}
{{ include "displays.selectorLabels" . }}
app.kubernetes.io/component: device-bridge
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/*
Cross-field checks a JSON schema cannot express. Fails the render with the
offending value so a bad release never reaches a pod restart loop.
*/}}
{{- define "displays.validate" -}}
{{- if not .Values.devices -}}
{{- fail "devices: at least one panel is required" -}}
{{- end -}}
{{- $seen := dict -}}
{{- range .Values.devices -}}
{{- if hasKey $seen .name -}}
{{- fail (printf "devices: duplicate device name %q" .name) -}}
{{- end -}}
{{- $_ := set $seen .name .kind -}}
{{- end -}}
{{- with .Values.weatherIdle -}}
{{- if .enabled -}}
{{- if not (hasKey $seen .device) -}}
{{- fail (printf "weatherIdle.device %q is not in devices" .device) -}}
{{- end -}}
{{- if ne (get $seen .device) "pixoo" -}}
{{- fail (printf "weatherIdle.device %q is kind %q; the weather loop needs frame uploads (pixoo)" .device (get $seen .device)) -}}
{{- end -}}
{{- if and (eq (float64 .latitude) 0.0) (eq (float64 .longitude) 0.0) -}}
{{- fail "weatherIdle: latitude and longitude are required" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/* config.json as read by internal/config. */}}
{{- define "displays.config" -}}
{{- $devices := list -}}
{{- range .Values.devices -}}
{{- $d := dict "name" .name "kind" .kind "address" .address -}}
{{- with .width }}{{ $_ := set $d "width" . }}{{ end -}}
{{- with .height }}{{ $_ := set $d "height" . }}{{ end -}}
{{- with .timeoutSeconds }}{{ $_ := set $d "timeout_seconds" . }}{{ end -}}
{{- $devices = append $devices $d -}}
{{- end -}}
{{- $cfg := dict "listen" ":8080" "devices" $devices -}}
{{- with .Values.weatherIdle -}}
{{- if .enabled -}}
{{- $_ := set $cfg "weather_idle" (dict "device" .device "latitude" .latitude "longitude" .longitude "interval_minutes" (int .intervalMinutes) "hold_minutes" (int .holdMinutes) "special_chance" (.specialChance | default 0.0 | float64) "special_minutes" (int (.specialMinutes | default 30))) -}}
{{- end -}}
{{- end -}}
{{- toPrettyJson $cfg -}}
{{- end -}}
