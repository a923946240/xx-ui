# Connection audit / 连接审计

Open **Traffic audit / 流量审计** in the operations section of the sidebar. Collection is off by default. This page covers the local Xray process; it does not claim to collect native tunnel or remote-node sessions.

## Enable collection

1. Configure an access log in **Xray settings**. Use unmasked addresses if you need source-IP attribution. Apply that configuration through the existing save/restart flow. Audit does not change routes, sniffing, or proxy credentials.
   Alternatively, select **Configure access log** on the audit warning and confirm. The panel backs up the current template under the database directory's private `audit-template-backups/` folder, preserves non-log sections and custom log paths, and removes address masking. Backup and target log files are restricted to the panel service account (Unix mode 0600 / protected Windows ACL); links and devices are rejected. If `loglevel` was `none`, access logging is enabled while error logging stays off. A running Xray may briefly restart; a stopped Xray stays stopped and must be started separately. A changed template revision is rejected. The running configuration and Xray stats API are checked with a bounded readiness wait; if application cannot be verified, the error identifies the backup and explicitly reports that the template was saved. An unavailable stats API requires manual verification. Audit collection remains a separate switch.
2. Open **Audit settings** and enable collection. New collection starts at the current log end; older log contents are not imported.
3. Optionally import a City/Country MMDB and an ASN MMDB under **Local position database**. Each upload is limited to 128 MiB. Use a database you are entitled to use; the project does not redistribute a database or require an online lookup service.
4. Generate a connection and refresh **Access records**. Check collection errors, source reset/gap events and unparsed records. These counters describe coverage; this feature is best-effort metadata collection, not a lossless packet recorder.

中文：先在 Xray 设置开启未脱敏的访问日志，再到“流量审计 → 审计设置”开启采集。开启后只记录新访问，可导入本地位置库；缺少位置库时来源位置显示未知。

## What the records mean

- Access records contain the observed source, destination, account name, inbound/outbound tags, timestamp and accepted/rejected status when available. An accepted record does not prove destination reachability or mean the connection remains open.
- A source IP is the address Xray observed. Behind another relay, NAT or a shared proxy, it may be an upstream address rather than the original device.
- Destinations contain the domain or IP present in the log. No reverse lookup, inferred resolved IP, HTTPS decryption or request-body recording is performed.
- Online IPs are a separate snapshot from Xray's supported online API. Older cores or a failing API display unavailable rather than inventing an online status.
- Upload/download is **per-account measured usage**, stored in minute buckets and displayed in hourly buckets. It is not exact usage per source IP, target or individual connection. Per-connection byte counts and end times are not provided by the current source.
- Usage filters are independent of access-record text filters. The date range is shared; select an account on the usage tab.
- Position data is local IP attribution, not a physical address. ASN organizations are not guaranteed to identify the access ISP.

## Retention and storage

Defaults are 7 days / 200,000 access records and 30 days of account usage. Access ingestion runs in bounded batches every 2 seconds. The access log acts as the on-disk queue; truncation/rotation can create visible coverage gaps. No extra per-connection goroutine or packet capture is added to the proxy path.

New batches trim excess access records; periodic cleanup deletes eligible history in batches of up to 2,000 rows per table. A large reduction of retention limits may require multiple batches, and the page reports pending cleanup. SQLite database files may not shrink after row deletion; the displayed database/WAL size is the whole panel database, not audit alone. No blocking VACUUM runs automatically.

The collector commits its cursor and records together and detects file identity changes, truncation and changed anchors. Account usage is appended inside the existing accounting transaction using a savepoint; an audit write failure must not discard normal accounting. The usage failure counter is process-local and explicitly labeled as such.

Exports contain at most 50,000 matching rows. Database rows are streamed to a private temporary CSV before download, so query failures are reported before a successful response begins. The temporary file is removed when the request ends. Cells that could be spreadsheet formulas are escaped.

## Access and maintenance

All audit endpoints require an interactive panel administrator session. API tokens (including admin tokens), node mTLS identities, subscription URLs and ordinary proxy users cannot read or export this browsing metadata. Mutations use the panel's existing CSRF checks.

Position files live in `audit-geo/city.mmdb` and `audit-geo/asn.mmdb` under the configured database directory. Back them up separately if needed; a database-only backup includes audit tables but does not embed the MMDB files.

## Verification

Run the existing Go and frontend tests. For the optional real core test, point `XRAY_E2E_BINARY` at the matching Xray binary and run:

```sh
go test ./internal/audit -run TestAuditRealXrayTCPUDP -v
```

This test creates an isolated loopback-only SS/SOCKS chain and local HTTP/UDP echo targets. It exercises TCP, UDP, observed metadata, actual account counters and cursor restart behavior without Internet targets. Its temporary freedom rule permits loopback only inside the test fixture.

The optional `AUDIT_GEO_TEST_DIR` points to a directory containing official MaxMind test fixtures named `city-test.mmdb` and `asn-test.mmdb`. Production IP information is never used by these tests.

For PostgreSQL verification, set `AUDIT_POSTGRES_TEST_DSN` to a disposable instance and run `go test ./internal/audit -run TestAuditPostgres -v`. The test creates its own uniquely named schema and removes that schema afterward.
