# Security Policy

## Supported Versions

Security fixes target the latest release only.

| Version | Supported |
| ------- | --------- |
| Latest  | Yes       |
| Older   | No        |

## Reporting a Vulnerability

Do not open a public GitHub issue for security problems.

Report privately through GitHub Private Vulnerability Reporting:

- For this repository, use its Security tab when private reporting
  is enabled there.
- If private reporting is not enabled here, use
  [Private Vulnerability Reporting for the main Eshu repository](https://github.com/eshu-hq/eshu/security/advisories/new)
  and name `eshu-local` as the affected repository.

Include the impact, reproduction steps, affected components, and any
suggested mitigation.

We aim to acknowledge reports promptly and coordinate disclosure
after a fix is available.

## Disclosure Guidelines

- Do not publicly disclose an issue before a fix is released.
- Avoid testing in ways that could harm users, systems, or data.
- Report in good faith with enough detail to reproduce the issue.

## Operational Notes

When running `eshu-local`:

- Keep dependencies up to date and review automated dependency
  update pull requests before merging them.
- Never commit credentials, tokens, or local environment files.
- The local SQLite code graph stays on your machine; treat it like
  source code, since it is derived from the worktrees you index.
