---
title: Let the assistant set up an app under a domain
summary: One sentence is enough. The assistant creates the subdomain at the DNS provider, picks the port, installs the app, gets the certificate and checks that it answers.
order: 16
related: [assistent/chat, app-vorlagen/installieren, dns/weg-waehlen]
keywords: [app, subdomain, domain, dns, ovh, service account, a record, aaaa, port, install, automatic, assistant, certificate, without approval, independent]
updated: 0.13.0
questions: Can the assistant set up an app under a subdomain? | Does the assistant create DNS records at OVH? | Why does the assistant ask for an approval for a new app?
---

Tell the assistant which app you want under which address, for example: “I want to reach Nextcloud at cloud.example.com.” It does the rest in one go.

## What it does {#ablauf}

1. **Create the subdomain.** It sets an A and an AAAA record at the DNS provider of the zone, pointing to CON10ER, and waits until the name servers serve them. If the name already points to CON10ER, for example through a wildcard record, this step is left out.
2. **Install the app.** It uses the template from the catalog, picks the stack name and free ports, generates the passwords and creates the route and the certificate. If there is a backup target and the template recommends a backup, it sets that up too.
3. **Check the address.** It waits until the app answers with a valid certificate and tells you the address. If something fails, it says why.

If something is missing that only you know, it asks for it. The language model never sees passwords. CON10ER shows them to you, masked, in the box **Access** of the card in the chat, together with the address and the DNS records, see [Access to the app](hb:assistent/seitenleiste#zugang). They are also on the page of the stack under **Secrets**.

Some apps let their first visitor create the administrator account. Such apps stay behind the sign-in of CON10ER until you have done that and chosen **Setup done, open for everyone** on the page of the stack.

## Prepare once {#vorbereiten}

- **Access to the DNS provider:** enter it under **Domains › DNS & certificates**, for OVH most easily with a service account. Without access the plan names the records you set yourself. CON10ER keeps checking them and goes on as soon as they are visible.
- **Ingress:** CON10ER must know its public address under **Domains › Ingress**.
- **Permissions:** you need the permissions to edit and deploy stacks, to manage domains and, for step 1, `dns:manage`. The role Administrator has all of them, the role Operator lacks `dns:manage`.

## Without an approval {#ohne-freigabe}

Otherwise the assistant shows a plan that you approve with one click. It runs without asking only if all of this is true:

- **The assistant may add addresses here on its own** is switched on for the DNS zone. Only a person can do that, not the assistant.
- You typed the app and the domain into the chat yourself, and your assistant works at the level **Independent**.
- The address is new: no record is replaced and no other route uses it.
- The app is from the official, signed catalog and becomes a new stack.
- All values are defaults of the template or appear in your messages.
- No four-eyes rule for deploys and no maintenance window stands in the way.

This way, text that the assistant merely reads, such as a log or a web page, cannot set up an app on your system.

> [!NOTE]
> If you delete the stack later, the DNS records stay at the provider. Remove them there when you no longer need them.
