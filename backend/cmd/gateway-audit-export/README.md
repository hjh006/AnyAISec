# Verified gateway audit archive

Run this standalone exporter on Linux or macOS. Its archive relies on Unix
file permissions, no-follow opens, advisory file locks and directory sync.
The Linux server image includes `scarlet-gateway-audit-export` for sites
that also have Windows endpoints.
Build with `go build ./cmd/gateway-audit-export` from `backend`.
Set `SCARLET_GATEWAY_CONTROL_TOKEN` to the node token bound to this workspace;
pass secrets through the environment, never flags or URLs.

```sh
./gateway-audit-export \
  -platform https://control.example.com \
  -workspace enterprise \
  -output /private/scarlet/audit.jsonl \
  -follow
```

The default checkpoint is `audit.jsonl.checkpoint`. Existing archive and checkpoint
files must be private regular files; new files use mode 0600 and directories 0700.
One process holds an exclusive archive lock. Do not rotate or truncate an active
archive; stop the exporter and select a new archive/checkpoint pair for rotation. Each page is checked against the
workspace, sequence, previous hash, event hashes and current server head. The
archive is fsynced before an atomic, fsynced checkpoint replacement. After a crash,
complete verified newline records recover a stale checkpoint; a partial last line
is truncated. A checkpoint ahead of its archive or a broken chain stops export.

`-follow` polls every 15 seconds and retries network/429/5xx failures without
advancing the checkpoint. Invalid chains, authentication errors and disk errors
stop the process. Omit `-follow` for one catch-up run. `-local` allows loopback HTTP
for development only. Retain both files together and point an existing log shipper
at the JSONL archive for external retention. The CLI does not provide a native
S3/GCS writer or an external trusted hash anchor; database-owner rewriting and
whole-archive replacement require a separately retained trusted checkpoint to detect.

Historical endpoint AI review entries that contain device, Skill or marker
identifiers are exported with `payloadWithheld: true`. Historical supplier invoice mappings, retired gateway
cache receipts and some configuration, inventory and credential entries use the
same representation. The archive retains their sequence, workspace and chain hashes. Export stops at the first such entry unless you supply its original
hash with `-trusted-withheld-hash`. Repeat the option for each withheld entry.
Use the exact 64-character lowercase hexadecimal hash from an independently
verified earlier archive or a trusted checkpoint for that sequence. A hash
supplied by the current export response does not establish independent trust.

Keep those pins with your trusted backup and supply them again on restart or
restore. The exporter checks each placeholder against its pin and checks the
chain links. It cannot recompute the withheld payload's hash or verify the
withheld content. Complete events are still verified from their contents,
including complete events already present in an older archive.
