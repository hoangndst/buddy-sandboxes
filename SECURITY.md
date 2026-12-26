# Security Policy

Buddy Sandboxes runs untrusted agent workloads and brokers credentials. Please report suspected vulnerabilities privately.

## Reporting a vulnerability

**Do not open a public GitHub issue, discussion, or pull request for a security report.**

Use GitHub private vulnerability reporting:

https://github.com/hoangndst/buddy-sandboxes/security/advisories/new

If you cannot use that form, email:

Hoang Nguyen <hoangndst@gmail.com>

Include:

- A description of the issue
- Steps to reproduce it
- The affected version, image tag, or commit
- The impact you observed, including any credential, isolation, or network exposure

## What to expect

Maintainers will review private reports and work on a fix when the report is confirmed. Please give maintainers a chance to investigate before any public disclosure.

## Supported versions

There are no tagged releases yet. Security fixes land on `main`.

## Scope

Reports about sandbox isolation, credential brokering, the API, the CLI, the console, published images, and the operator are in scope. A missing defense in a local lab that the docs already describe as required setup is usually not a vulnerability by itself. When in doubt, report it privately.
