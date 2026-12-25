# Security policy

SoapDeck handles client certificates, private keys and service credentials, so security reports are welcome and taken seriously.

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**. Do not open a public issue for a security problem.

Include what you can of:

- the SoapDeck version (`soapdeck version`) and operating system
- what an attacker can do, and what they need first (a malicious WSDL, a project file someone opens, a network position, a local account)
- steps or a small project that reproduces it

You will get an acknowledgement within a few working days. Once a fix is released, the advisory credits you unless you prefer otherwise.

## Supported versions

Fixes go into the latest release. Please check that a problem still exists there before reporting.

## What SoapDeck is designed to protect

These are the security properties SoapDeck aims for. A way around any of them is a vulnerability:

- The local server listens on the loopback interface only, requires a per-run token, and checks the `Host` header against DNS rebinding. Other accounts on the same computer can connect to it, but get nothing: the token goes only to the browser that SoapDeck started, and to whoever has the link it prints in the terminal.
- Secrets (passwords, tokens, private keys, sensitive header values) are encrypted at rest with a key held by the operating system, and are never written to project files, bundles, history or MCP tool output. That includes secrets in addresses, in variables named like one, and in a UsernameToken typed into a message. Scripts, data tables, other fields of a message and received responses are kept as they are; SoapDeck warns when a table or message it exports seems to hold a password.
- Scripts in projects (test scripts, mock dispatch) run in a sandbox without file system, network, process or timer access, with time limits. They cannot see or change what other projects do.
- The HTML preview of responses runs in a sandboxed frame with scripts and remote content blocked.
- The MCP server is read-only unless started with `-allow-send`, and only sends to hosts allowed with `-allow-host` when that is set. Without it, saved logins and variables only go to hosts that the projects use. A `Host` header has to name such a host too. An address the agent gives to `load_wsdl` is held to the same hosts and never gets variables filled in.
- An imported project is only ever written to a folder you picked, and symbolic links inside project folders are not followed. In that folder, SoapDeck removes only files it wrote itself.
- Loading a WSDL stops at 2,000 documents or 256 MB, and reading a reply at 64 MB, so a server cannot fill the memory with them.
- A redirect to another host, or from https to http, is not followed when sending a message.
- Commands and code that SoapDeck writes for you to copy treat names, addresses and messages from a project as text, so a shell or compiler finds nothing to run in them. Your own code templates decide their quoting themselves.
- When a project folder changes outside SoapDeck, for example after a `git pull`, reloading it does not bring your saved passwords into requests that go to another server, through another proxy or with fewer certificate checks before you have seen the change and agreed. This includes hosts that come from variables the project sets.
- Variable values are not sent to a WSDL address from an imported project before you have seen its servers and agreed.

Opening a project file from someone else should never run code outside these sandboxes or send your stored secrets anywhere.

## Test keys in this repository

`testdata/keys/` contains private keys and certificates generated only for the test suite. They protect nothing and must never be used for real services.
