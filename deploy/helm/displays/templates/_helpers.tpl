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
{{- define "displays.brightnessLabels" -}}
{{ include "displays.selectorLabels" . }}
app.kubernetes.io/component: brightness-schedule
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/*
Pod labels for the brightness jobs: deliberately no app.kubernetes.io/instance.
The egress NetworkPolicy selects the displayd pods by name+instance and allows
only the panel IPs, cluster DNS and public HTTPS; these jobs talk to the
in-cluster Service, so they must stay outside that selector.
*/}}
{{- define "displays.brightnessPodLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/component: brightness-schedule
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/* "HH:MM" wall-clock transition -> daily cron "M H * * *". */}}
{{- define "displays.brightnessCron" -}}
{{- $p := splitList ":" . -}}
{{- printf "%d %d * * *" (int (index $p 1)) (int (index $p 0)) -}}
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
{{- $boards := dict -}}
{{- range .Values.busBoards -}}
{{- if hasKey $boards .name -}}
{{- fail (printf "busBoards: duplicate board name %q" .name) -}}
{{- end -}}
{{- $_ := set $boards .name true -}}
{{- if not (hasKey $seen .device) -}}
{{- fail (printf "busBoards %q: device %q is not in devices" .name .device) -}}
{{- end -}}
{{- if ne (get $seen .device) "pixoo" -}}
{{- fail (printf "busBoards %q: device %q is kind %q; bus boards need frame uploads (pixoo)" .name .device (get $seen .device)) -}}
{{- end -}}
{{- end -}}
{{- if and .Values.busBoards (not .Values.transit.existingSecret) -}}
{{- fail "busBoards need transit.existingSecret: a Secret holding the OneBusAway key" -}}
{{- end -}}
{{- with .Values.brightnessSchedule -}}
{{- if .enabled -}}
{{- if not (hasKey $seen .device) -}}
{{- fail (printf "brightnessSchedule.device %q is not in devices" .device) -}}
{{- end -}}
{{- if eq .nightStart .nightEnd -}}
{{- fail "brightnessSchedule: nightStart and nightEnd must differ" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/* Public HTTPS egress: Open-Meteo for the weather loop, OneBusAway for bus boards. */}}
{{- define "displays.httpsEgress" -}}
{{- if or .Values.weatherIdle.enabled .Values.busBoards -}}true{{- end -}}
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
{{- $_ := set $cfg "weather_idle" (dict "device" .device "latitude" .latitude "longitude" .longitude "interval_minutes" (int .intervalMinutes) "hold_minutes" (int .holdMinutes) "special_chance" (.specialChance | default 0.0 | float64) "special_minutes" (int (.specialMinutes | default 30)) "holidays" (or (not (kindIs "bool" .holidays)) .holidays)) -}}
{{- end -}}
{{- end -}}
{{- if .Values.busBoards -}}
{{- $boards := list -}}
{{- range .Values.busBoards -}}
{{- $stops := list -}}
{{- range .stops -}}
{{- $st := dict "id" (toString .id) "label" .label -}}
{{- with .routes }}{{ $_ := set $st "routes" (toStrings .) }}{{ end -}}
{{- $stops = append $stops $st -}}
{{- end -}}
{{- $b := dict "name" .name "device" .device "stops" $stops -}}
{{- with .pollSeconds }}{{ $_ := set $b "poll_seconds" (int .) }}{{ end -}}
{{- with .lookaheadMinutes }}{{ $_ := set $b "lookahead_minutes" (int .) }}{{ end -}}
{{- $boards = append $boards $b -}}
{{- end -}}
{{- $_ := set $cfg "bus_boards" $boards -}}
{{- $_ := set $cfg "transit" (dict "base_url" .Values.transit.baseUrl "timeout_seconds" (int (.Values.transit.timeoutSeconds | default 10))) -}}
{{- end -}}
{{- with .Values.publicBaseURL }}{{ $_ := set $cfg "public_base_url" . }}{{ end -}}
{{- toPrettyJson $cfg -}}
{{- end -}}
