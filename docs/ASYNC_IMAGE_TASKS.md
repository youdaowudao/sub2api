# Asynchronous Image Tasks

Asynchronous image tasks let clients submit long-running OpenAI-compatible and Gemini native image requests without keeping one HTTP connection open. The server returns a task ID, executes the generation in the background, and stores the finished originals for later download. This avoids proxy/CDN response timeouts such as Cloudflare 524 during generation. Existing routing, billing, moderation and concurrency controls still apply. Gemini native tasks additionally prevent repeated upstream generation after dispatch.

This guide covers the implementation in v0.2.30-1 (2026-12-19). The feature must be enabled and the appropriate groups, accounts and storage must be configured on each installation.

## Endpoints

The authenticated gateway exposes these submit and poll endpoints.

```text
POST /v1/images/generations/async
POST /v1/images/edits/async
POST /v1beta/models/{model}:generateContent/async
GET  /v1/images/tasks/{task_id}
```

The Images aliases are `/images/generations/async`, `/images/edits/async`, and `/images/tasks/{task_id}`. The Gemini native submit endpoint uses `/v1beta` and always returns the `/v1/images/tasks/{task_id}` polling path.

| Submit protocol | Supported API key groups | Request format |
| --- | --- | --- |
| Images generation and edits | OpenAI, Grok, or Composite resolving to OpenAI or Grok | The corresponding synchronous Images JSON or multipart payload, subject to the selected provider's capabilities |
| Gemini native generation and edits | Composite resolving to Gemini | Non-streaming `application/json` with `generationConfig.responseModalities` containing `IMAGE` |

Streaming image requests are rejected. Enable image generation on the group and ensure that the requested public model is allowed and resolves to an eligible account. The Gemini native async endpoint requires a Composite group even when the corresponding native synchronous request works in a regular Gemini group. Gemini API key and service account types are eligible, as are OAuth accounts that use the native non-streaming response path. OAuth accounts that require Code Assist streaming are excluded.

### Composite image groups

A single Composite API key can serve GPT Image, Grok and Gemini native image requests. Administrators can create a Composite group or switch an existing OpenAI group to Composite in the group editor (outside simple mode), retaining its group ID and customer keys. The front-end Image display category is independent of the actual group platform. The quick import image-group setting and canvas connection support eligible OpenAI and Composite groups.

Use the existing group route registry to resolve each public model by endpoint. For example, a deployment using the public aliases `nano-banana-2`, `nano-banana-2.1`, `nano-banana-3` and `nano-banana-pro` can configure the following prefix routes if its corresponding accounts support those models.

| Public model prefix | Endpoint | Target platform |
| --- | --- | --- |
| `nano-banana-` | `gemini` | Gemini |
| `nano-banana-` | `responses` | OpenAI |
| `nano-banana-` | `chat_completions` | OpenAI |

The last two routes preserve older clients if the existing OpenAI accounts serve those models. Set an upstream model override only when necessary. Preserve existing Images routes and use explicit OpenAI routes for `grok-*` aliases served by OpenAI accounts. Provide explicit `model` values in client requests. When OpenAI Images requests omit `model`, the Composite default is `gpt-image-2.6-sunburst` and the regular OpenAI group default remains `gpt-image-2`.

Before converting a live group, record its settings, model allowlist, account mappings and pricing cards. Test representative existing Images, Responses, Chat and Gemini requests in a test Composite group first. Preserve the concrete provider tags on existing price cards and verify billing after conversion. A shared group that also serves video or speech needs those paths checked too. See [Composite Groups](COMPOSITE_GROUPS.md) for routing precedence and administration endpoints.

The local-storage result download endpoint is a normal HTTPS GET using the
temporary authorization embedded in the returned URL (no API key header):

```text
GET /v1/images/tasks/{task_id}/content/{index}?token={temporary_token}
```

There is no no-prefix alias for this content endpoint. The first image has
index 0. Clients should use the exact URL in the task result.

## Enabling the feature

Asynchronous image tasks are **disabled by default**. Both submit protocols use the same image storage selection and enable switch. Choose a persistent local directory or an S3-compatible bucket. Redis retains task metadata and compact result links. Saving storage settings requires step-up 2FA when that gate is enabled.

### Local disk (single server)

Open **Admin → Backup → Image and video object storage**. Choose **Local disk**
as the image storage method, check **Enable asynchronous image generation**, and
save. The page suggests a dedicated directory under the data directory and the
public HTTPS API address. You can edit both. The server creates a missing
directory, verifies that it can write, read, and remove a probe file, and
validates the address format. No S3 credentials or service restart are needed.

Use an absolute, private (0700) directory on a persistent volume dedicated to
this feature. The address must be the HTTPS origin through which clients can
reach this API, without a path (except an optional trailing slash),
credentials, query, or fragment. The save checks syntax without contacting the
address. Keep any old origin available until tasks accepted before a change
finish and their images expire.

This mode runs on a single application instance. The default capacity is
10 GiB across current and previous local directories. Capacity covers visible
files and reserved writes. Allow free space for other services. Changing the
storage method, directory, or address applies to new submissions. Accepted
tasks keep their original target, and existing links keep their original
expiry. Changing the image method does not change video or backup storage.

Disabling asynchronous images makes new submissions return 404. If the
selected local storage is unavailable or full, new submissions return 503
without running generation. Accepted work and existing downloads continue to
use their original settings.

Each successful image is stored locally once, with a private file and
temporary link; Redis retains the original task record and compact result only.
Images are available for one hour from completion; the server scans once per
minute and on startup to delete expired private files. Cleanup continues when
the submit switch is off. With the same persistent disk and Redis records, a
completed task remains downloadable across process restarts until expiry.

### S3-compatible object storage

When S3 is selected, the switch and complete S3 configuration are required for new async tasks. Otherwise submit returns `404` without creating a task. Offloading keeps large Images `b64_json` and Gemini inline image data out of Redis.

#### From the admin UI

**Admin → Backup → Image and video object storage.** Select **S3** as the image storage method, configure the storage account and enable asynchronous image generation. Saving takes effect for new submissions without a container restart.

Because the async image storage and the database backup share one S3 client, the form defaults to **reusing the backup S3 configuration**: it borrows the endpoint, region and credentials already configured above and keeps only its own bucket and prefix, so backups stay under `backups/` while images go to `images/`. Leave the bucket empty to use the backup bucket as well. Untick the box to point images at a completely separate account.

Turning the switch off stops new submissions but keeps already-accepted tasks pollable, so nothing in flight is stranded.

### From the config file

An explicitly saved image storage method takes precedence over deployment
configuration. Without a saved method, the legacy `image_storage.local_dir`
(and `IMAGE_STORAGE_LOCAL_DIR`) selects local disk when nonempty. The original
`local_base_url` and `local_max_bytes` settings and environment equivalents
remain supported. The saved asynchronous image switch takes precedence over
the deployment switch. A deployment that already uses S3 keeps its configured
target when only the image storage method changes.

Configure an S3-compatible object store (AWS S3, Cloudflare R2, Aliyun OSS, MinIO, …) in `config.yaml` (all keys also accept the `IMAGE_STORAGE_*` environment overrides):

```yaml
image_storage:
  enabled: true
  endpoint: "https://<account_id>.r2.cloudflarestorage.com"  # AWS 官方可留空
  region: "auto"
  bucket: "my-images"
  access_key_id: "..."
  secret_access_key: "..."
  prefix: "images/"
  force_path_style: false          # MinIO/path-style buckets set true
  public_base_url: ""              # set to return public_base_url/key直链; empty → presigned URL
  presign_expiry_hours: 24         # presigned link TTL when public_base_url is empty
  max_download_bytes: 33554432     # cap when re-hosting an upstream image URL (32MB)

image_task_result_ttl_seconds: 86400 # terminal task result retention; also accepts IMAGE_TASK_RESULT_TTL_SECONDS
```

`image_task_result_ttl_seconds` controls how long a completed or failed task remains in Redis after it reaches a terminal state. It defaults to 24 hours; non-positive values use the default. It does not change the processing-task retention or the image execution timeout. The same duration is used for Redis expiration and the returned `expires_at`. Local originals still have a one-hour file retention period (`result_expires_at`). If the configured task TTL is shorter, the download authorization record expires first and the original link returns 404 until the file is removed by the existing cleanup.

When a task completes, its delivered originals are uploaded to the bucket and `result.data[].url` points to a stored object using either `public_base_url/key` or a time-limited presigned URL. Images results have `b64_json` removed. An Images offload error marks the task as `failed`. Gemini results contain only the delivered URLs and can retain other valid originals when an individual upload fails. See the result and failure rules below.

Presigned URLs last 24 hours by default. Object retention is controlled by the bucket's lifecycle policy and a URL may also stop working if the object is removed or its access configuration changes. Task polling does not renew an existing S3 URL. The one-hour local cleanup rule applies only to local files.

Gemini tasks require an absolute HTTPS download URL, including when presigned URLs are used. For `SVG_LAYERING`, configure a valid `server.frontend_url` and an S3 download hostname distinct from both the frontend hostname and the request API hostname. The server checks this destination before accepting the task and stores SVG objects with `Content-Type: image/svg+xml` and `Content-Disposition: attachment`. Verify that the selected download domain and any download proxy preserve the attachment header. Keep SVG originals on a separate download hostname in S3 mode even if other images use a public base URL.

To support a different vendor beyond the S3-compatible client, implement the `service.ImageStorage` interface (`Save(ctx, key, contentType, data) (url, error)`) and provide it in place of the S3 implementation. A storage implementation used for Gemini tasks must also support deriving the download address through `DownloadURL(ctx, key)` before submission.

#### Troubleshooting: the endpoints return 404 after enabling

`404 async image tasks are not enabled` means `image_storage` did not resolve to a complete configuration, so the feature stayed off. The route exists either way — the 404 comes from the handler, not from an unregistered path, which makes it easy to mistake for a missing build.

Check the startup log for:

```text
WARN image_storage.enabled is true but object storage is not fully configured; async image tasks are disabled  missing_keys=[...]
```

`missing_keys` names exactly which credentials were empty when the config was loaded.

Note that releases **before v0.1.161 silently dropped `IMAGE_STORAGE_ENDPOINT`, `_BUCKET`, `_ACCESS_KEY_ID`, `_SECRET_ACCESS_KEY` and `_PUBLIC_BASE_URL`** when they were supplied only through the environment: those keys had no registered default, and viper cannot see an environment variable for a key it does not already know about. Deployments driven purely by `environment:` — which is what `deploy/docker-compose.yml` does by default — therefore reported `enabled: true` with empty credentials and 404'd on every async call. On an affected release the workaround is to also place the `image_storage` block in `/app/data/config.yaml` (copy it from `deploy/config.example.yaml`); once the keys exist in the file, the environment overrides apply normally.

Other causes of `404` include an unsupported effective platform for Images, or a Gemini native async request without a Composite group resolving to Gemini. Check the group platform and the endpoint-specific route, then verify the group image-generation permission, model allowlist and account availability. An unknown or expired task ID, or polling with a different key of the same user, returns `image task not found`. A storage failure can also return `503`. Read the returned error message before taking action.

## Submit a task

### OpenAI-compatible Images

```bash
curl -i https://api.example.com/v1/images/generations/async \
  -H 'Authorization: Bearer sk-...' \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "gpt-image-1",
    "prompt": "A lighthouse during a winter storm",
    "size": "1536x1024"
  }'
```

### Gemini native images

Use the public model name in the URL and send the native Gemini request body. The following example requests 8K generation with a configured `nano-banana-3` model. Actual supported sizes and aspect ratios depend on the upstream model.

```bash
curl -i https://api.example.com/v1beta/models/nano-banana-3:generateContent/async \
  -H 'Authorization: Bearer sk-...' \
  -H 'Content-Type: application/json' \
  -d '{
    "contents": [{"role": "user", "parts": [{"text": "A lighthouse during a winter storm"}]}],
    "generationConfig": {
      "responseModalities": ["IMAGE"],
      "imageConfig": {"imageSize": "8K", "aspectRatio": "16:9"}
    }
  }'
```

The same endpoint accepts reference images and edits using ordered `contents[].parts[]` with text and `inlineData` (MIME type and base64 data). Send the chosen previous original again for a subsequent edit. The native fields are forwarded through the existing Gemini handler. Upstream models may support the following operations.

| Operation | Native request fields |
| --- | --- |
| Generation and reference-image editing | `generationConfig.imageConfig.imageSize`, `aspectRatio` and text/reference parts |
| Transparent image | `imageConfig.background` with the upstream's supported transparent setting |
| Mask editing | Reference parts with `imageMetadata.referenceType` set to `BASE_IMAGE` and `MASK` respectively |
| Standalone upscaling | `imageConfig.task: "UPSCALE"`, target `imageSize` and one original image |
| Layered SVG | `imageConfig.task: "SVG_LAYERING"` and `responseModalities` containing `IMAGE` (for example `["TEXT", "IMAGE"]`) |

Use the exact camel-case fields shown here. The gateway does not guarantee upstream image size, transparency, mask accuracy, SVG element structure or support for a particular operation. Gemini native synchronous and legacy Responses/Chat clients keep their respective existing protocols.

### Optional image capability routing

Native Gemini image requests can optionally send `X-Image-Capabilities` (for example, `svg_image_id,svg_embedded_image_id`). The header accepts repeated values and comma-separated lowercase IDs. Clients that omit it continue to submit ordinary requests as before. Protocol fields automatically identify known structural capabilities. Administrators can configure account capabilities for each actual upstream model; an explicitly unsupported required capability excludes that account, and the existing account scheduling order applies to the remaining candidates. Missing or unconfigured IDs are allowed. The header does not modify the request body, permissions, upstream headers, or the actual image operation.

| Capability | ID |
| --- | --- |
| Standard 4K / 8K output | `output_4k`, `output_8k` |
| Multiple reference images | `multi_reference` |
| Transparent generation, edit, cutout, recolor | `transparent_generate`, `transparent_edit`, `transparent_cutout`, `transparent_recolor` |
| Standalone upscaling / 8K upscaling | `upscale`, `upscale_8k` |
| Native mask editing / 8K mask editing | `mask_edit`, `mask_8k` |
| SVG from text / bitmap | `svg_from_text`, `svg_from_image` |
| SVG text with specified IDs / embedded-image ID / bitmap with specified IDs | `svg_text_id`, `svg_embedded_image_id`, `svg_image_id` |
| Precise SVG source editing | `svg_xml_edit` |
| Transparent cutout from an 8K source | `transparent_8k_input` |
| Separate PNG layers | `png_layers` |

A syntactically invalid header is rejected before task acceptance. If no eligible account can satisfy the requirements before dispatch, the task reports the capability failure without sending an upstream generation request. Use the native protocol's actual operation fields as usual.

### Task acceptance

The server stores the initial task in Redis and responds with `202 Accepted`:

```json
{
  "id": "imgtask_0123456789abcdef0123456789abcdef",
  "task_id": "imgtask_0123456789abcdef0123456789abcdef",
  "object": "image.generation.task",
  "status": "processing",
  "created_at": 1784092800,
  "expires_at": 1784179200,
  "poll_url": "/v1/images/tasks/imgtask_0123456789abcdef0123456789abcdef"
}
```

`Location` contains the polling path and `Retry-After: 3` provides the recommended polling interval.

The initial receipt confirms acceptance. It does not guarantee generation, billing or successful transfer to storage. Some upstream account, quota and scheduling checks take place during background execution. Save `task_id` as soon as it is received. If the connection fails or the 202 receipt is missing a valid task ID, the submission outcome is uncertain and the client should avoid automatically submitting a new generation.

## Poll a task

Use the same API key that submitted the task:

```bash
curl https://api.example.com/v1/images/tasks/imgtask_0123456789abcdef0123456789abcdef \
  -H 'Authorization: Bearer sk-...'
```

While work is in progress:

```json
{
  "id": "imgtask_0123456789abcdef0123456789abcdef",
  "task_id": "imgtask_0123456789abcdef0123456789abcdef",
  "object": "image.generation.task",
  "status": "processing",
  "created_at": 1784092800,
  "expires_at": 1784179200
}
```

On success, `result.data[]` contains links to the stored originals. For Images tasks, `result` mirrors the synchronous image API body with stored URLs in place of the original image data. Gemini native tasks return a compact `result` containing `data[].url` entries. Local results also include `result_expires_at` (Unix seconds). The following is an Images result in local storage.

```json
{
  "id": "imgtask_0123456789abcdef0123456789abcdef",
  "task_id": "imgtask_0123456789abcdef0123456789abcdef",
  "object": "image.generation.task",
  "status": "completed",
  "http_status": 200,
  "image_url": "https://api.example.com/v1/images/tasks/imgtask_0123456789abcdef0123456789abcdef/content/0?token=EXAMPLE",
  "result": {
    "created": 1784092923,
    "data": [{"url": "https://api.example.com/v1/images/tasks/imgtask_0123456789abcdef0123456789abcdef/content/0?token=EXAMPLE"}]
  },
  "created_at": 1784092800,
  "completed_at": 1784092923,
  "expires_at": 1784179323,
  "result_expires_at": 1784096523
}
```

For URL responses, `image_url` mirrors the first `data[].url` for simple clients. Download all entries in `result.data[]` using their exact URLs without sending the customer's API key.

### Gemini native result handling

The server extracts original inline images from `candidates[].content.parts[]` in their original order. It skips thought images, text, file references and invalid image data, accepting at most one original per part. It stores valid PNG, JPEG, WebP and GIF originals without re-encoding. For `SVG_LAYERING`, it also validates and stores original SVG bytes and requires at least one successfully stored SVG to report completion. Any returned bitmap previews are optional and the SVG can appear at any position in `data[]`. A Gemini `result` with two delivered S3 originals has this shape.

```json
{
  "data": [
    {"url": "https://images.example.com/example-preview.png"},
    {"url": "https://images.example.com/example-original.svg"}
  ]
}
```

An invalid candidate, corrupt individual image or failed individual storage operation does not prevent other usable Gemini originals from being delivered. The task succeeds only if at least one required original is successfully stored. A complete prompt rejection, top-level upstream error or missing required original causes failure. Images tasks continue to use their existing result and storage failure handling.

Determine the file type from the actual download response and content. Save SVG as a file and use a bitmap preview when one is available. In local mode the SVG response carries `Content-Disposition: attachment`, a sandbox Content Security Policy and `X-Content-Type-Options: nosniff`. S3 SVG delivery uses the separate download hostname and attachment metadata described above.

### Failed tasks and time windows

On failure, the task reaches `failed` and exposes the applicable error object, including a sanitized upstream reason where available. For example:

```json
{
  "id": "imgtask_0123456789abcdef0123456789abcdef",
  "task_id": "imgtask_0123456789abcdef0123456789abcdef",
  "object": "image.generation.task",
  "status": "failed",
  "http_status": 502,
  "error": {
    "type": "api_error",
    "message": "Upstream request failed"
  },
  "created_at": 1784092800,
  "completed_at": 1784092923,
  "expires_at": 1784179323
}
```

Successful submit and poll responses include `Cache-Control: no-store`, preventing a CDN from caching the `processing` state. Task metadata expires 24 hours after creation or a terminal-state update. Local image links have their own one-hour expiry from completion. The task can remain `completed` until its record expires even after its image link expires. The background execution deadline defaults to 30 minutes. Local result completion and Gemini native result completion in either storage mode have a separate five-minute budget. The deadlines cannot establish whether an upstream generation actually stopped.

Task ownership is scoped to both user and API key. Unknown task IDs and IDs owned by another key both return `404`, avoiding task-existence disclosure. Polling remains available when the completed generation used the key's remaining balance; normal authentication, disabled-key, user, IP, and group checks still apply.

## Gemini native large images and billing

The following limits apply independently. Check the effective configuration, including any stricter reverse proxy limits, before accepting large-image traffic.

| Stage | Implementation and defaults |
| --- | --- |
| Request body | `server.max_request_body_size` and `gateway.max_body_size` both default to 256 MiB. All inline base64 reference images and the rest of the JSON body count toward the effective limit. Compressed requests also have existing decompression and memory limits. |
| Upstream response | **Admin → Settings → Request Forwarding → Gemini native image response read limit** defaults to 200 MiB (`gemini_image_response_read_max_mib`). For eligible native non-streaming image responses, the effective limit is the larger of this value and `gateway.upstream_response_read_max_bytes` (default 128 MiB). Setting the specialized limit to 0 uses the global limit. |
| Decoded original | A Gemini task accepts at most 200 MiB per original, additionally bounded by the response limit and base64 expansion. A 200 MiB JSON response can carry at most about 150 MiB of decoded data before allowing for JSON overhead. The existing Images URL-download limit `image_storage.max_download_bytes` is a separate limit. |
| Memory | Gemini background tasks reserve shared memory for the response and original processing before upstream dispatch. A task can fail if the shared budget is exhausted. Raising byte limits increases the reservation and can reduce allowed concurrency. |
| Upstream waiting | `gateway.response_header_timeout` defaults to 600 seconds for the normal Gemini upstream connection. Set the deployment's wait limit and relevant proxy timeouts to accommodate actual long-running image requests. A wait of 900 seconds may be appropriate for a slow 8K upstream. Client submit, status polling and file download have their own timeouts. |

Deploy the database migration `279_usage_log_image_size_8k.sql` together with the code that records the `8K` image size. Under the existing image billing path, a configured 8K card tier takes precedence and a missing 8K tier or missing tier price falls back to the 4K tier. An explicitly configured zero price retains the existing price fallback rules. The usual group/channel price selection, group multiplier and token billing settings still apply. The site administrator controls actual prices. The gateway's existing image accounting can count images differently from the final delivery list (for example, thought images can count toward observed image usage while being excluded from saved originals). A zero recorded image count does not establish zero cost. A confirmed generation can still be billed if subsequent storage fails. Polling and result downloads do not create another billable generation.


## Recover the original task after disconnection

1. Persist the returned `task_id` and use the original API key. After a
   connection failure, poll the same task ID; keep the original three-second
   polling interval (`Retry-After: 3`).
2. When the status becomes `completed`, save each original from its exact
   `result.data[].url`. The first link is also in `image_url`.
3. If a download was interrupted, repeat GET of the same authorized URL while
   it is valid. For local results, verify the complete response according to
   Content-Length. Do not issue another generation request to restore the same
   result.

A local result link returns 200 with the complete image before
`result_expires_at`, `404` for an unknown or invalid authorization,
`410 image_result_expired` when the authorized link has expired, or
`503 image_result_unavailable` if the file or task record cannot be read.
A partial image stream is interrupted, not followed by JSON. Range is ignored.
Local responses are private and not cacheable. Treat the link as a temporary
credential, and configure any reverse proxy not to log its token.

If a locally stored task or a Gemini native task using S3 is still recorded as `processing` 35 minutes after creation, polling reports `unknown` with `error.type=result_unknown`. The original result and billing outcome remain unconfirmed. A late original result can still complete normally. For local and Gemini native tasks, a `failed` status can report `result_unknown`, `image_result_unavailable`, or a confirmed upstream business error. Do not automatically regenerate. Older Images tasks using S3 retain their existing status behavior.

Gemini native asynchronous generation reuses the existing scheduling path before dispatch. After the main server enters the upstream HTTP send operation, this task will not resend generation on the same account, select another account for a second dispatch, or follow an upstream redirect. A lost receipt, manual resubmission or retry internal to an upstream supplier is outside that per-task guarantee. Existing OpenAI-compatible Images generation continues to use its own failover rules.

Recovery requires the original task ID and an original result that the main server actually obtained. It cannot restore a lost initial 202 without an ID, an upstream response the server never received, lost Redis records, expired files, or an in-progress execution interrupted by a process crash. A server process restart does not replay interrupted generation tasks. Completed tasks remain recoverable while their Redis records and original download targets are available.
