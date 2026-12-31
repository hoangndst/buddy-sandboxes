---
title: "Privacy Policy"
description: "How the hosted Buddy Sandboxes deployment handles information"
---

# Privacy Policy

Effective date: December 31, 2026

This policy explains how the hosted Buddy Sandboxes deployment handles information. It covers the console at bsbx.hoangndst.com, the API at buddy-sbx.hoangndst.com, the command-line tool when used with this deployment, the sandboxes and agents it runs, and the website at buddy.hoangndst.com. Hoang Nguyen operates this deployment.

This policy does not cover copies of Buddy Sandboxes that other people run themselves.

## Signing in

You can sign in with GitHub or a Buddy access token. When you sign in with GitHub, Buddy reads your GitHub profile and email addresses. When it creates your account, it keeps your GitHub account ID, your GitHub username, and a verified email address. If you link GitHub to an existing account, it keeps your GitHub account ID and username. Buddy uses the GitHub access token only to read this information during sign-in and does not store that token.

Buddy does not offer sign-in with Google. The sign-in page asks for a GitHub account or a Buddy access token. Buddy does not request a Google profile or a Google email address to create or manage an account.

Buddy uses a session cookie to keep you signed in. The cookie expires after seven days, and a session ends sooner after 12 hours without activity. Short-lived cookies also protect the sign-in and connection steps. Signing out removes the session cookie from your browser and requests that Buddy end the current session.

## Information Buddy stores

Buddy stores the following to run the service:

- Account details, namespace memberships, and invitations, including invited email addresses.
- Agents, schedules, skills, and threads.
- Task records, including prompts, responses, logs, and file changes.
- Detailed run events, including the tools an agent called and the results they returned.
- Memories that agents save for later use.
- Files in sandboxes and workspaces.
- Audit events. Namespace audit events include your name, email address, IP address, and browser or client details. Connector audit events include the method, path, and outcome of each request.

## Namespaces, API keys, and connected services

Buddy organizes work in namespaces. Credentials and connectors belong to a namespace. Only its owners and admins can add, change, or remove them.

Owners and admins can add API keys for AI providers such as OpenAI and Anthropic, including compatible providers at a custom address. They can also add GitHub repository credentials and connect other services through connectors. Buddy encrypts these credentials and connector access and refresh tokens before storing them in its PostgreSQL database.

Some agent tools, such as Antigravity, can keep their own sign-in inside a workspace. That sign-in is stored with the workspace files.

Buddy uses these credentials to run agents and reach connected services. The access a connector receives depends on the permissions requested for it. If no specific permissions are set, Buddy may request all the permissions that service offers.

Any member of a namespace can run its shared agents. Those runs can use the namespace's credentials and the connectors attached to the agent. Members can also see the namespace's task records, run events, and agent memories.

## How information is shared

- **AI providers.** When an agent runs, Buddy sends model requests to the AI provider configured for that agent. These requests can include prompts, files, memories, and data retrieved through connectors.
- **Connected services.** An agent can send data to repositories and other services connected in the namespace.
- **Hosting providers.** Vercel hosts the console and Cloudflare hosts the website. They process traffic to deliver those pages.

Buddy does not sell your information.

## Google user data

### What Buddy requests

Buddy does not request Google user data for sign-in. Sign-in requests GitHub account data, as described above, or a Buddy access token.

This application does not include a built-in Google Drive, Gmail, Google Calendar, or other Google API client, and it does not ship a fixed list of Google scopes. Google user data is requested only when a namespace owner or admin connects a Google service through a connector and approves Google's consent screen.

For that connection, Buddy requests the Google user data covered by the scopes shown on that consent screen. Buddy chooses the scope in this order: the scope entered when the connection starts, otherwise the default scope saved for that connector, otherwise the scopes the Google authorization server advertises. If no scope is set and the authorization server advertises scopes, Buddy requests those advertised scopes. The granted scope is stored with the connection. If the granted permissions allow changes, agents can also change data in that Google service.

The Google services and the categories of Google user data are the ones named on that consent screen. Buddy does not request other Google user data for that connection.

### How that data is used

Buddy uses Google user data only to carry out the work that people in the namespace ask their agents to do with the connected Google service. That work can include reading the Google data the granted scopes allow, and changing that data when the granted scopes allow changes. Buddy does not use Google user data to sign a person in.

### How it is stored

Buddy encrypts Google access and refresh tokens with AES-256-GCM before storing them in its PostgreSQL database. Buddy also stores the granted scope with that connection.

Data an agent retrieves from Google, or content based on it, can be kept in run events, task responses and logs, agent memories, and workspace files. Those records are stored so the namespace can review the work. They are not stored as a separate Google account profile.

### How it is protected

Google access and refresh tokens are encrypted before they are stored. Only namespace owners and admins can add, change, disconnect, or delete the Google connection and its tokens. The tokens are not placed in the sandbox for the agent to keep.

Retrieved Google data kept in task records, run events, memories, and files is limited to the namespace. Members of that namespace can see those records. People outside the namespace cannot use the connection. The operator does not read Google user data unless you agree to access for specific data, it is needed for security such as investigating abuse, or the law requires it.

### Who it is shared with

- The AI provider configured for the agent receives Google user data that is part of a model request, so the agent can complete the task.
- Other members of the namespace can use the connection through shared agents and can see Google user data kept in task records, run events, and agent memories. Connect a Google account only in a namespace whose members you trust with that data.
- An agent can pass Google user data to another service connected in the namespace when a task calls for it.
- The connected Google service receives the requests the agent makes with the granted scopes.

Buddy does not sell Google user data. Buddy does not share Google user data for advertising, credit, or lending.

### Limits on use

Buddy Sandboxes' use and transfer to any other app of information received from Google APIs will adhere to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), including the Limited Use requirements.

Buddy does not sell Google user data, use it for advertising, or use it to assess creditworthiness or for lending. Buddy does not use Google user data, including data from Google Workspace APIs, to develop, improve, or train generalized or non-personalized AI or machine learning models, and does not transfer it to others for that purpose.

### Retention and deletion

Google tokens stay in Buddy until the connection is disconnected, its credential is deleted, or the namespace is deleted. Other Google user data follows the retention periods below. Disconnecting does not remove data already kept in task records, memories, or files.

To remove that data, a namespace owner or admin can delete agent memories through the API, and files in a writable workspace can be deleted while its sandbox is running. Buddy has no control for deleting a single task record. Those records are deleted with the account of the person who ran the task or with the namespace. To ask for earlier deletion of Google user data, email the contact below.

### Disconnecting and revoking access

A namespace owner or admin can choose Disconnect on the Google connection to remove the tokens Buddy stored. Deleting only the connector leaves those tokens in place.

Disconnecting in Buddy does not revoke the authorization in your Google account. To revoke it, remove Buddy's access at [myaccount.google.com/connections](https://myaccount.google.com/connections). Anyone who granted access can do this, even without admin rights in the namespace.

## How long Buddy keeps information

- Detailed run events are deleted about 14 days after they are recorded, once the run has finished.
- Namespace audit events are deleted after about 90 days.
- Task records, including responses and logs, are kept until the account of the person who ran them or the namespace is deleted.
- Credentials and connectors are kept until they are deleted or the namespace is deleted.
- Agent memories are kept until they or their agent are deleted. Deleting a namespace also deletes its agents.
- Files in persistent workspaces can remain after a sandbox is deleted. They are kept until they or their storage are deleted, or the namespace is deleted.
- Connector audit events are kept until the namespace is deleted.
- System audit events, which record an account ID, an action, its target, and the time, have no set expiry.

## Removing credentials and disconnecting services

A namespace owner or admin can delete a saved API key, repository credential, or connector credential. Choosing Disconnect on an OAuth connection removes the access and refresh tokens Buddy stored for it. Buddy keeps basic details of that connection, such as the permissions granted, until the credential is deleted. Deleting a connector leaves its credential and tokens in place, so disconnect or delete the credential as well.

Removing a credential or disconnecting in Buddy does not revoke the key or the authorization at the other service. To fully revoke access, delete the key or remove Buddy's authorization in that service's settings.

## Deleting your account

Unless you are a platform administrator, you can delete your account from your account settings. Platform administrators cannot delete their own accounts.

Deleting your account removes your Buddy account, your Buddy access tokens, your linked sign-in identities, the tasks you ran, and the namespaces you own that have no other members, along with their credentials, agents, tasks, and files.

Before deleting your account, transfer ownership of any shared namespace you own or remove its other members, and cancel or finish your active tasks in shared namespaces. Buddy may also ask you to wait if a namespace is still being set up or another user still depends on one of your namespaces.

Some information stays in shared namespaces after you leave: credentials and connectors you added, including their tokens, agents, schedules, and memories, thread titles, workspace files, and audit events. Audit events there can include your name and email address until they expire. Ask a namespace owner or admin to remove credentials and other content before you delete your account.

Buddy keeps system audit events, including one recording that the account was deleted. Deleting your Buddy account does not delete data held by other services or revoke your authorizations there.

## Changes to this policy

Updates will be posted at [https://buddy.hoangndst.com/privacy/](/privacy/) with a new effective date. If Buddy changes how it uses Google user data, it will tell affected users before the change applies.

## Contact

For privacy questions or requests to access or delete your information, email [hoangndst@gmail.com](mailto:hoangndst@gmail.com).
