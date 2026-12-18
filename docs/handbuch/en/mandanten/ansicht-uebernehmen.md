---
title: Take over view
summary: As operator you see CON10ER for a limited time the way a tenant administrator, a certain person or a provider sees it – with a reason, a notice to the people concerned and a complete log.
order: 40
related: [mandanten/provider, mandanten/verwalten, zugriff/benutzer-und-rollen]
open_in: /settings/server/support-access
open_in_label: Support access
keywords: [take over view, view as, impersonation, support, why do they see this, view only, allow changes, operator support]
updated: 0.6.0
---

When someone reports “I don’t see the backups”, you don’t have to guess: you take over their view and see CON10ER exactly as they do – with their permissions, in their tenant.

## Starting {#starten}

The orange **Take over view** button is under **Settings › Server › Tenants** (for a tenant) and under **Settings › Tenant › Users & roles** (for a person). Orange means: an operator tool – the tenant’s administrators do not see the button.

In the dialog you choose:

- **As whom?** – as *tenant administrator* (everything an administrator of this tenant sees), as *a certain user* (exactly this person’s permissions) or as *provider administrator* (provider tenants only, with their sub-tenants).
- **Reason** – e.g. the ticket number. It is recorded in the audit log and in the notice to the people concerned.
- **Duration** – 15 minutes up to the longest duration allowed under Support access. The view then ends on its own; **+15 min** extends it, but never beyond the longest duration.
- **Mode** – **View only** (default) or **Allow changes**.

## How you recognise it {#rahmen}

A frame around everything means: you are not in your own view. The colour shows whose view it is – green a person, indigo a tenant administrator, purple a provider. A bar at the top shows the mode, the time left and **End – back to my view**; the bottom of the sidebar offers the same way back.

While the view runs, your own tools are gone: the server settings, your user menu and your personal settings. The tenant switcher is fixed (lock) and the AI assistant is off.

## View only and allow changes {#modus}

In **View only** the server refuses every change before it happens – terminals, shells and file downloads included. Reading logs works. Every attempt is logged as *blocked*.

**Allow changes** must be permitted under Support access and asks for your second factor again at the start (your password without a second factor). The permissions of the borrowed view then apply – never more than you hold yourself, and never permissions of the whole server.

Not possible in any view: showing secret values, the support bundle, the AI assistant, approvals in the person’s name and anything on your own account.

## Why do they see this? {#warum}

In the view of a person, the green bar has the support tool **Why do they see this?**. From the person’s real roles, groups and host bindings it explains which permissions the current page needs, which they hold and where they are missing – and who can change that. The person does not see the tool.

## Who learns about it? {#hinweis}

Every start, every end, every page opened and every action is in the **server audit log** and in the **tenant’s audit log** – as “Marc Backes for Lena Fischer”. The person concerned and the tenant’s administrators get a notice in the **inbox** and by e-mail. Only the operator decides who is told, under **Support access**; the tenant cannot switch the notice off.

## Security {#sicherheit}

The view is tied to your sign-in session: it only applies in that session, ends with it (sign-out, expiry, ending the session) and cannot be started or used with an API token. Support access lists every view active right now, and you can end each of them.
