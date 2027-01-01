{{/* The labels of a component of Aviary: (list $ "supervisor"). */}}
{{- define "aviary.labels" -}}
app.kubernetes.io/name: aviary
app.kubernetes.io/component: {{ index . 1 }}
{{- end }}

{{/* The labels of the sandboxes' worker pool, as JSON. The sandboxes'
templates select their workers by them. */}}
{{- define "aviary.pool" -}}
{{ dict "aviary-project.dev/pool" .Release.Namespace | toJson }}
{{- end }}

{{/* The address of an image: the one that a value names, or else that of files/images.yaml, at
the mirror of its registry if it has one: (list $ "postgres" .Values.database.postgres.image). */}}
{{- define "aviary.image" -}}
{{- $root := index . 0 -}}
{{- $name := index . 1 -}}
{{- $image := index . 2 -}}
{{- if not $image -}}
{{- $image = get ($root.Files.Get "files/images.yaml" | fromYaml) $name -}}
{{- if not $image -}}
{{- fail (printf "the chart has no image %s of its own: name one in the values" $name) -}}
{{- end -}}
{{- $registry := splitList "/" $image | first -}}
{{- with get $root.Values.mirrors $registry -}}
{{- $image = print . (trimPrefix $registry $image) -}}
{{- end -}}
{{- end -}}
{{- $image -}}
{{- end }}

{{/* The address of an image that Substrate pulls, which it takes only by its digest: as
aviary.image, and what the value is called. */}}
{{- define "aviary.pinned" -}}
{{- $image := include "aviary.image" . -}}
{{- if not (regexMatch "@sha256:[0-9a-f]{64}$" $image) -}}
{{- fail (printf "%s: %q does not name a digest, as registry.example.com/image@sha256:... does" (index . 3) $image) -}}
{{- end -}}
{{- $image -}}
{{- end }}

{{/* The host that sandboxes reach in place of localhost. A sandbox can only be let to a host by
its name, so an address has the one that localhost.yaml gives it. */}}
{{- define "aviary.localhost" -}}
{{- if regexMatch "^[0-9.]+$" .Values.egress.localhost -}}
aviary-localhost.{{ .Release.Namespace }}.svc.cluster.local
{{- else -}}
{{- .Values.egress.localhost -}}
{{- end -}}
{{- end }}

{{/* The image of the Supervisor, which the Jobs run too. */}}
{{- define "aviary.supervisor" -}}
{{- include "aviary.image" (list . "aviary-supervisor" .Values.supervisor.image) -}}
{{- end }}

{{/* The built-in sandboxes as the Supervisors take them, as JSON: each with its
image, and its resources or else the sandboxes'. Helm keeps a null that removed one from the
release before. */}}
{{- define "aviary.builtins" -}}
{{- $builtins := dict -}}
{{- range $name, $builtin := .Values.sandbox.builtins -}}
{{- if not (kindIs "invalid" $builtin) -}}
{{- $image := include "aviary.pinned" (list $ (printf "aviary-harness-%s" $name) $builtin.image (printf "sandbox.builtins.%s.image" $name)) -}}
{{- $resources := mergeOverwrite (deepCopy $.Values.sandbox.resources) ($builtin.resources | default dict) -}}
{{- $limits := $resources.limits | default dict -}}
{{- if not (and $limits.cpu $limits.memory) -}}
{{- fail (printf "sandbox.builtins.%s.resources.limits or sandbox.resources.limits must have both cpu and memory" $name) -}}
{{- end -}}
{{- $_ := set $builtins $name (dict "image" $image "resources" $resources) -}}
{{- end -}}
{{- end -}}
{{- toJson $builtins -}}
{{- end }}

{{/* The image of the runner, which every sandbox runs. */}}
{{- define "aviary.runner" -}}
{{- include "aviary.pinned" (list . "aviary-runner" .Values.runner.image "runner.image") -}}
{{- end }}

{{/* Whether the chart installs its PostgreSQL: unless database.external
names one. */}}
{{- define "aviary.postgres" -}}
{{- with .Values.database.external -}}
{{- if not (or .secret .substrateOwner .substrateReadWrite .aviary) }}true{{ end -}}
{{- end -}}
{{- end }}

{{/* The Secret with the connection strings of the database, in the release
namespace and in ate-system. */}}
{{- define "aviary.databaseSecret" -}}
{{- .Values.database.external.secret | default "aviary-database" -}}
{{- end }}

{{/* The host of the chart's PostgreSQL. */}}
{{- define "aviary.postgresHost" -}}
{{- printf "aviary-postgres.%s.svc:5432" .Release.Namespace -}}
{{- end }}

{{/* The fixed passwords of the chart's PostgreSQL, which its network
policy guards. */}}
{{- define "aviary.postgresPasswords" -}}
admin: postgres
substrateOwner: substrate-owner
substrateReadWrite: substrate-readwrite
aviary: aviary
{{- end }}

{{/* The connection strings of the database: those of database.external,
or those of the chart's PostgreSQL. */}}
{{- define "aviary.connections" -}}
{{- if include "aviary.postgres" . -}}
{{- $passwords := include "aviary.postgresPasswords" . | fromYaml -}}
{{- $at := printf "@%s/aviary?sslmode=disable" (include "aviary.postgresHost" .) -}}
substrateOwner: {{ printf "postgresql://substrate_owner_user:%s%s" $passwords.substrateOwner $at | quote }}
substrateReadWrite: {{ printf "postgresql://substrate_readwrite_user:%s%s" $passwords.substrateReadWrite $at | quote }}
aviary: {{ printf "postgresql://aviary:%s%s" $passwords.aviary $at | quote }}
{{- else -}}
{{- with .Values.database.external -}}
substrateOwner: {{ required "database.external.substrateOwner is required without database.external.secret" .substrateOwner | quote }}
substrateReadWrite: {{ required "database.external.substrateReadWrite is required without database.external.secret" .substrateReadWrite | quote }}
aviary: {{ required "database.external.aviary is required without database.external.secret" .aviary | quote }}
{{- end -}}
{{- end -}}
{{- end }}

{{/* The Secret in the release namespace with the master keys. */}}
{{- define "aviary.masterKeySecret" -}}
{{- .Values.auth.masterKey.secret | default "aviary-master-key" -}}
{{- end }}

{{/* The Secret in the release namespace with the encryption keys. */}}
{{- define "aviary.encryptionSecret" -}}
{{- .Values.encryption.secret | default "aviary-encryption" -}}
{{- end }}

{{/* The Secret in the release namespace with the URL of the event log. */}}
{{- define "aviary.eventsSecret" -}}
{{- .Values.events.external.secret | default "aviary-events" -}}
{{- end }}

{{/* The fixed password of the chart's Valkey, which its network policy
guards. */}}
{{- define "aviary.valkeyPassword" -}}
aviary-valkey
{{- end }}

{{/* The environment that gives a container the database's URL. */}}
{{- define "aviary.databaseEnv" -}}
- name: AVIARY_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ include "aviary.databaseSecret" . }}
      key: aviary
{{- end }}

{{/* The container that migrates the database's schema before a pod's
Supervisor starts. It waits for the database, which may start with the
Supervisors. The Supervisors of two releases can share a schema, so the
previous release's keep running meanwhile. */}}
{{- define "aviary.migrate" -}}
- name: migrate
  image: {{ include "aviary.supervisor" . }}
  args: ["migrate"]
  env:
    {{- include "aviary.databaseEnv" . | nindent 4 }}
  resources:
    {{- toYaml .Values.supervisor.resources | nindent 4 }}
  securityContext:
    {{- include "aviary.containerSecurity" . | nindent 4 }}
{{- end }}

{{- define "aviary.podSecurity" -}}
runAsNonRoot: true
seccompProfile:
  type: RuntimeDefault
{{- end }}

{{- define "aviary.containerSecurity" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end }}

{{/* The Secret in the release namespace with the access key of the object
storage of files, if any. */}}
{{- define "aviary.filesSecret" -}}
{{- $own := .Values.objectStorage.files -}}
{{- if not $own.location -}}
{{- include "substrate.objectStorageSecret" . -}}
{{- else if $own.secret -}}
{{- $own.secret -}}
{{- else if $own.accessKeyId -}}
aviary-files
{{- end -}}
{{- end }}

{{/* Restarts the Supervisors when a credential in the values changes that they
read at start. The chart does not see a change inside a Secret that the values
only name. */}}
{{- define "aviary.credentialsChecksum" -}}
{{- $files := empty .Values.objectStorage.files.location | ternary .Values.objectStorage .Values.objectStorage.files -}}
{{- list .Values.database.external.aviary .Values.events.external.uri $files.accessKeyId $files.secretAccessKey | toJson | sha256sum -}}
{{- end }}

{{/* The Supervisors' environment for the object storage that keeps the files
of messages: objectStorage.files, or the snapshots' storage under aviary/. */}}
{{- define "aviary.filesEnv" -}}
{{- $own := .Values.objectStorage.files }}
{{- if $own.location }}
- name: AVIARY_FILES_LOCATION
  value: {{ $own.location | quote }}
- name: AWS_REGION
  value: {{ $own.region | quote }}
{{- with $own.endpoint }}
- name: AWS_ENDPOINT_URL
  value: {{ . | quote }}
{{- end }}
- name: AWS_S3_USE_PATH_STYLE
  value: {{ $own.pathStyle | quote }}
{{- with include "aviary.filesSecret" . }}
- name: AWS_ACCESS_KEY_ID
  valueFrom:
    secretKeyRef:
      name: {{ . }}
      key: accessKeyId
- name: AWS_SECRET_ACCESS_KEY
  valueFrom:
    secretKeyRef:
      name: {{ . }}
      key: secretAccessKey
{{- end }}
{{- else }}
- name: AVIARY_FILES_LOCATION
  value: {{ printf "%s/aviary/" (include "substrate.location" . | trimSuffix "/") | quote }}
{{- include "substrate.objectStorageEnv" . }}
{{- end }}
{{- end }}

{{/*
The schema of the status of the chart's resources, which ends with its properties. Until
a Supervisor has seen a resource, the default has whoever waits for it, such as Helm,
know that its conditions are still to come.
*/}}
{{- define "aviary.status" -}}
type: object
default: {observedGeneration: -1}
properties:
  observedGeneration: {type: integer, format: int64}
  conditions:
    type: array
    x-kubernetes-list-type: map
    x-kubernetes-list-map-keys: [type]
    items:
      type: object
      required: [type, status, lastTransitionTime, reason, message]
      properties:
        type: {type: string}
        status: {type: string, enum: ["True", "False", "Unknown"]}
        observedGeneration: {type: integer, format: int64, minimum: 0}
        lastTransitionTime: {type: string, format: date-time}
        reason: {type: string}
        message: {type: string}
{{- end }}

{{/*
The schema of what names a key of a Secret in the namespace of the resource.
*/}}
{{- define "aviary.secretRef" -}}
description: A key of a Secret in this namespace, which a RoleBinding must let the Supervisors read.
type: object
required: [name, key]
properties:
  name: {type: string, minLength: 1, maxLength: 253}
  key: {type: string, minLength: 1, maxLength: 253}
{{- end }}

{{/*
The schema of the name of something else that the space holds, of at most as many
characters as given.
*/}}
{{- define "aviary.named" -}}
type: string
maxLength: {{ . }}
pattern: '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'
{{- end }}

{{/*
The properties of a value of the requests to an endpoint, and the rule for them.
*/}}
{{- define "aviary.value" -}}
value:
  description: The value in plain text.
  type: string
  minLength: 1
secretRef:
  {{- include "aviary.secretRef" . | nindent 2 }}
storeRef:
  description: A key of one of the space's secret stores.
  type: object
  required: [name, key]
  properties:
    name:
      {{- include "aviary.named" 63 | nindent 6 }}
    key: {type: string, minLength: 1}
{{- end }}

{{- define "aviary.oneValue" -}}
- rule: '[has(self.value), has(self.secretRef), has(self.storeRef)].exists_one(given, given)'
  message: give one of value, secretRef and storeRef
{{- end }}

{{/*
The schema of the headers of an endpoint, at most as many as given.
*/}}
{{- define "aviary.headers" -}}
type: array
maxItems: {{ . }}
x-kubernetes-list-type: map
x-kubernetes-list-map-keys: [name]
items:
  type: object
  required: [name]
  x-kubernetes-validations:
    {{- include "aviary.oneValue" . | nindent 4 }}
  properties:
    name: {type: string, minLength: 1, maxLength: 200}
    {{- include "aviary.value" . | nindent 4 }}
{{- end }}

{{/*
The schema of how the requests to an endpoint are authorized.
*/}}
{{- define "aviary.auth" -}}
description: >-
  UserToken has the requests carry the token of the person whose turn it is, where
  callers sign in and auth.userTokenHosts names the host.
type: string
enum: [UserToken]
{{- end }}

{{/*
The rule for the names of what a space holds.
*/}}
{{- define "aviary.heldName" -}}
- rule: self.metadata.name.size() <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')
  message: a name has only lowercase letters, digits and hyphens, and at most 63 characters
{{- end }}
