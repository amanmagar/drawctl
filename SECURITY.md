# Security Policy

## Supported Versions

Security fixes are applied to the latest minor release line of `drawctl`:

| Version | Supported |
| :--- | :--- |
| `0.1.x` | :white_check_mark: |

## Reporting a Vulnerability

**Do not open a public GitHub issue for security vulnerabilities.**

Please report vulnerabilities privately using **GitHub Private Vulnerability Reporting**:

1. Open the repository's **Security** tab on GitHub: <https://github.com/amanmagar/drawctl/security/policy>
2. Click **Report a vulnerability**.
3. Include a minimal reproduction, affected `drawctl version`, and impact description.

## Scope Notes

We especially appreciate private reports involving:

- **Secret redline bypasses:** any code path allowing `.env*`, `*.tfvars`, `*.tfstate`, `*.pem`, `*.key`, Kubernetes `Secret` `data`/`stringData`, or Terraform `sensitive = true` default values to enter `RepoFacts`, `DiagramIR`, `.drawio`, or `.drawio.svg`.
- **Path traversal or temp-path leakage:** reading outside the target repository root, symlink escapes, or emitting absolute local filesystem paths in exported diagrams.
- **Repository config safety:** bypassing the exit-code-`2` rejection of `api_key` in repository `drawctl.yaml`.
- **Remote resolver safety:** command injection or unsafe URL handling when fetching GitHub, GitLab, Terraform Registry, or OpenTofu Registry targets.
