---
title: The assistant on every page
summary: Open the assistant on any page. It knows what you are looking at, completes tasks on its own and asks only when it is delicate – you follow along live and can undo.
order: 15
related: [assistent/chat, assistent/freigaben, tresor/ueberblick, zugriff/vier-augen]
keywords: [side panel, panel, dock, open assistant, context, page, show me, undo, stop, live, follow, vault, secret, run, adjust, dangerous, confirm]
updated: 0.14.0
questions: How do I change the compose.yaml with the assistant? | Can the assistant set a secret from the vault? | How do I undo a change of the assistant?
---

The assistant is not only on the **AI assistant** page but on **every page**: click **Assistant** at the top. A side panel opens on the right; the button stays filled while it is open. You can switch pages – the conversation stays the same.

## The side panel {#leiste}

- **Tabs “Assistant” and “Help”:** the help for pages and fields (the **?**) appears in the same place. **Ask the assistant** asks about the section you are reading.
- **Width:** drag the handle on the left (or use the arrow keys on it), 360 to 720 pixels. CON10ER remembers the width for you.
- **Over the page:** the panel lies over the right part of the page and does not change its size. You can keep using and scrolling the page next to it. **Collapse** or **Close** shows what is underneath; **Esc** closes the panel too, unless you are typing in a field of the page.
- **Top right:** **History** (earlier conversations, new conversation), **AI settings** (the gear, see [How independently the assistant works](hb:assistent/chat#selbstaendig)), **Open full screen** (the AI assistant page with the same conversation), **Collapse** (a narrow edge stays) and **Close**.
- The panel always fits the window height; the conversation scrolls inside it and the page does not get longer.

There is **one conversation per person** across all pages. Older conversations are in the history and on the AI assistant page.

## What the assistant sees {#kontext}

Below the header you see the **context**, for example “Stack nextcloud · compose.yaml” or “Domains · overview”. It goes to the assistant with every message, so that “here” and “this” are clear. **×** removes an entry for this page; the eye next to it means: the assistant knows which page you are looking at.

The context only names what is on the screen. It gives the assistant **no** additional rights: every tool checks your rights itself. Below the input the panel suggests tasks that fit the page, for example **Change the memory limit** on a stack – as long as no plan is waiting.

## Checking and running plans {#plan}

The assistant carries out most changes at once and shows them as a card **Done without asking**, see [How independently the assistant works](hb:assistent/chat#selbstaendig). For everything that deletes or is delicate it shows a **plan** as a card. Every step says exactly what happens:

- **Compose changes** line by line with line numbers (red removed, green new).
- **Domains**: new route (address → stack), target service and port, certificate and DNS.
- **Secrets**: which value is set – always masked, see [Vault and secrets](#tresor).
- The **risk** of each step (low, medium, high) and steps CON10ER inserts by its rules (backup before, health check after).

You decide with the buttons below the plan:

- **Run:** the selected steps run. The checkboxes select a beginning of the plan; the rest stays as an open request.
- **Adjust:** write what should be different. Your message replaces the plan and the assistant proposes a new one.
- **Reject:** nothing happens.

By default the steps run right away; **change** picks a maintenance window or a time of your own. If your tenant switched on the four-eyes principle, it applies here as well: a second authorised person approves, see [Four-eyes approvals](hb:zugriff/vier-augen).

## Dangerous steps {#gefaehrlich}

Deleting a stack with its volumes, removing a volume, restoring a backup or removing a host: CON10ER runs such steps only after you type the **name** of what is affected. The dialog shows what is lost and whether CON10ER makes a backup first. CON10ER checks the typed name again on the server – also when the assistant proposed the step.

## Following along live {#live}

After **Run** the card shows each step with its state (done, running, waiting). You can switch pages meanwhile, the plan keeps running.

- **Stop after this step:** the running step finishes, the remaining steps then wait as a new request. A health check stays with its deploy.
- The **page updates itself**: if the plan changes the stack you are looking at, the editor reloads the draft and briefly marks the changed lines in green. Secrets that were set and new domain routes are highlighted. The affected page says “The assistant is working here”.
- **Show me** opens the affected page and marks the change. If the panel hides too much of it, it collapses; a click on the edge brings it back.

## Access to the app {#zugang}

When a plan has installed an app or deployed a stack, its card then shows the box **Access**: the address, whether it can be reached yet, the user, the passwords of the template that CON10ER generated, and the DNS records CON10ER set.

Passwords are masked. The eye shows the value, **Copy** copies it without showing it. Both need the permission `stack:secrets.read` and are recorded in the audit log; without the permission you only see the name. The language model never gets the values. If you changed a password in the app, CON10ER still shows the one from the installation.

## Undo {#rueckgaengig}

When the plan is done, the notice **Changed by the assistant** appears at the bottom with **Undo**; the card has the same button, for example **Undo (Revision 14)**. For compose changes CON10ER then deploys the previous revision again.

Undo works only while nobody changed the stack again since (new draft or new deploy). Otherwise ask the assistant for a new plan. Other changes – new vault values or domain routes, for example – CON10ER does not undo with one click; the assistant proposes a plan for that as well.

## Vault and secrets {#tresor}

In the built-in assistant these rules apply to the [vault](hb:tresor/ueberblick):

- **Read:** the assistant reads entries with `vault_read` – name, kind, purpose, targets and whether it may use them. It never sees the value; in the chat, the plan and the audit log it shows as `••••`. CON10ER inserts the value only in the step that needs it, for example as a stack secret.
- **Store:** the assistant creates entries and stores new values – generated by CON10ER or entered by you –, always as a step of a plan you approve.
- **Never delete:** only a person deletes vault entries. CON10ER blocks it in the tool, in the plan and in the API; an attempt is recorded as denied in the audit log.

When a plan sets a secret, the step shows a protected field with the origin of the value: **taken from vault entry …**, **generated by CON10ER** or **a person enters it**. Before you run it you can choose **generate (32 characters)** or **enter it yourself** instead. The eye shows a sealed value if you may read the stack's secrets (`stack:secrets.read`); this is recorded in the audit log. Values from the vault cannot be shown.

The settings of an entry still apply: if AI use of an entry is **off** or not allowed for the built-in assistant, the assistant does not use it. It stores values only if you hold `vault:manage` yourself. MCP connections and service accounts do not store vault values.

## Rights and audit log {#rechte}

The assistant acts with **your** rights, limited to the Assistant role and the settings under **What may the assistant do at most?** You always confirm dangerous steps yourself. The audit log records every action as “by the assistant, approved by …” with your name; what ran without asking as “independently by the assistant, on behalf of …”. When you look into a tenant as the operator (view as …), the assistant is off there.
