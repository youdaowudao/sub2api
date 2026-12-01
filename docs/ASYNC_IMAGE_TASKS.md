# Asynchronous Image Tasks

Asynchronous image tasks let clients submit long-running OpenAI-compatible image requests without keeping one HTTP connection open. This avoids proxy/CDN response timeouts such as Cloudflare 524 while preserving the existing image routing, billing, moderation, concurrency, and failover behavior.

## Endpoints

The authenticated gateway exposes both `/v1` paths and their existing no-prefix aliases:

```text
POST /v1/images/generations/async
POST /v1/images/edits/async
GET  /v1/images/tasks/{task_id}
```

The aliases are `/images/generations/async`, `/images/edits/async`, and `/images/tasks/{task_id}`.

Only OpenAI and Grok groups are supported. Requests use the same JSON or multipart payload as the corresponding synchronous endpoint. Streaming image requests are rejected because a polled task returns one final JSON result.

The local-storage result download endpoint is a normal HTTPS GET using the
temporary authorization embedded in the returned URL (no API key header):

```text
GET /v1/images/tasks/{task_id}/content/{index}?token={temporary_token}
```

There is no no-prefix alias for this content endpoint. The first image has
index 0. Clients should use the exact URL in the task result.

## Enabling the feature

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

### Existing S3 object storage (unchanged)

Asynchronous image tasks are **disabled by default**. With local storage unselected, they retain the original object storage gate. When the switch is off — or the S3 credentials are incomplete — the async endpoints return `404` and never create a task or write to Redis. This is deliberate: without offloading, large `b64_json` results (several MB each, e.g. `gpt-image-1`) would accumulate in Redis and exhaust its memory.

#### From the admin UI

**Admin → Backup → Image and video object storage.** Select **S3** as the image storage method. Saving takes effect for new submissions without a container restart.

Because the async image storage and the database backup share one S3 client, the form defaults to **reusing the backup S3 configuration**: it borrows the endpoint, region and credentials already configured above and keeps only its own bucket and prefix, so backups stay under `backups/` while images go to `images/`. Leave the bucket empty to use the backup bucket as well. Untick the box to point images at a completely separate account.

Saving requires step-up 2FA when that gate is enabled, for the same reason the backup S3 form does: changing the target redirects generated content to another account.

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
```

When a task completes, each generated image is uploaded to the bucket and the result is rewritten to a compact form: `data[].url` points at the stored object (a permanent `public_base_url/key` link, or a time-limited presigned URL) and `b64_json` is removed. Only this small JSON is stored in Redis. If an upload fails, the task is marked `failed` rather than persisting the raw base64.

To support a different vendor beyond the S3-compatible client, implement the `service.ImageStorage` interface (`Save(ctx, key, contentType, data) (url, error)`) and provide it in place of the S3 implementation.

#### Troubleshooting: the endpoints return 404 after enabling

`404 async image tasks are not enabled` means `image_storage` did not resolve to a complete configuration, so the feature stayed off. The route exists either way — the 404 comes from the handler, not from an unregistered path, which makes it easy to mistake for a missing build.

Check the startup log for:

```text
WARN image_storage.enabled is true but object storage is not fully configured; async image tasks are disabled  missing_keys=[...]
```

`missing_keys` names exactly which credentials were empty when the config was loaded.

Note that releases **before v0.1.161 silently dropped `IMAGE_STORAGE_ENDPOINT`, `_BUCKET`, `_ACCESS_KEY_ID`, `_SECRET_ACCESS_KEY` and `_PUBLIC_BASE_URL`** when they were supplied only through the environment: those keys had no registered default, and viper cannot see an environment variable for a key it does not already know about. Deployments driven purely by `environment:` — which is what `deploy/docker-compose.yml` does by default — therefore reported `enabled: true` with empty credentials and 404'd on every async call. On an affected release the workaround is to also place the `image_storage` block in `/app/data/config.yaml` (copy it from `deploy/config.example.yaml`); once the keys exist in the file, the environment overrides apply normally.

Two further causes of a 404 that are unrelated to storage: the API key's group must be on the **OpenAI or Grok** platform (any other platform, or a key with no group at all, yields `Images API is not supported for this platform`), and a task may only be polled with the **same API key that submitted it** — polling with a different key of the same user returns `image task not found` by design.

## Submit a task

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

On success, `result` mirrors the synchronous image API body, except each image is stored locally or in the configured S3 bucket: `data[].url` points at the stored image and `b64_json` is stripped. Local results also include `result_expires_at` (Unix seconds); existing S3 results do not change:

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

For URL responses, `image_url` mirrors the first `data[].url` for simple clients. On failure, the task reaches `failed` and exposes the original OpenAI-compatible error object where available:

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

All submit and poll responses include `Cache-Control: no-store`, preventing a CDN from caching the `processing` state. Task metadata expires 24 hours after its latest state update. Local image links have their own one-hour expiry; an expired task result remains `completed` until the task record itself expires. The existing task execution context has a 30-minute deadline, not a guarantee of the upstream's actual stop time. Local result completion has a separate five-minute budget.

Task ownership is scoped to both user and API key. Unknown task IDs and IDs owned by another key both return `404`, avoiding task-existence disclosure. Polling remains available when the completed generation used the key's remaining balance; normal authentication, disabled-key, user, IP, and group checks still apply.


## Recover the original task after disconnection

1. Persist the returned `task_id` and use the original API key. After a
   connection failure, poll the same task ID; keep the original three-second
   polling interval (`Retry-After: 3`).
2. When the status becomes `completed`, save each image from its exact
   `result.data[].url`. The first link is also in `image_url`.
3. For local results, repeat GET of the same authorized URL if the image
   download was interrupted. Verify the response is complete according to
   Content-Length. Do not issue another generation request to restore the
   same result.

A local result link returns 200 with the complete image before
`result_expires_at`, `404` for an unknown or invalid authorization,
`410 image_result_expired` when the authorized link has expired, or
`503 image_result_unavailable` if the file or task record cannot be read.
A partial image stream is interrupted, not followed by JSON. Range is ignored.
Local responses are private and not cacheable. Treat the link as a temporary
credential, and configure any reverse proxy not to log its token.

If a locally stored task is still recorded as `processing` 35 minutes after
creation, polling reports `unknown` with `error.type=result_unknown`;
this is an unconfirmed result, not proof that generation or billing failed.
A late original result can still complete normally. A local `failed` status
reports that a final deliverable could not be obtained or stored, including
`result_unknown` or `image_result_unavailable`, or the original explicit
upstream business error where available. Do not automatically regenerate.

Recovery requires the original task ID and an original result that the main
server actually obtained. It cannot restore a lost initial 202 without an ID,
an upstream response the server never received, lost Redis records, expired
files, or an in-progress execution interrupted by a process crash. No paid
generation is automatically replayed. Existing synchronous image endpoints,
video handling, backup and billing are unchanged.
