# Local TLS-inspection roots (optional)

Some laptops run antivirus HTTPS scanning (for example Avast Web Shield) or sit behind a
corporate proxy that re-signs TLS traffic. Windows trusts that root, but Linux containers
do not. As a result `go mod download` fails with `x509: certificate signed by unknown authority`.

Fix: export the **public** root certificate as PEM into this folder as `<name>.crt`.

```powershell
$c = Get-ChildItem Cert:\LocalMachine\Root | Where-Object { $_.Subject -like "*Avast*" } | Select-Object -First 1
"-----BEGIN CERTIFICATE-----`n" + [Convert]::ToBase64String($c.RawData,'InsertLineBreaks') + "`n-----END CERTIFICATE-----" |
  Set-Content -Encoding ascii backend\certs\local-tls-inspection-root.crt
```

- `*.crt` and `*.pem` files here are **gitignored**. They are machine-specific and never committed.
- The Dockerfile trusts them only in the build stage. The runtime image never contains them.
- The dev container (`make test`) trusts them through `SSL_CERT_DIR`.
