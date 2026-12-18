---
title: Personal settings
summary: Profile with display name, e-mail address, language, time zone and picture, plus password, second factor, API tokens and signed-in devices in one place.
order: 15
related: [zugriff/passwort-vergessen, zugriff/e-mail-benachrichtigungen, zugriff/zwei-faktor]
open_in: /settings/profile
open_in_label: Profile & e-mail
keywords: [account, profile, e-mail, address, language, time zone, picture, avatar, sessions, devices, confirm]
updated: 0.6.0
---

Everything that only concerns you is under **Settings › Personal** (marked green): **Profile & e-mail**, **Security** (password, second factor, passkeys), **Sessions**, **My notifications**, **Language & display** and **My API access**. You open it with **Settings** at the bottom of the sidebar or from the menu with your name (**Personal settings**). What applies to everyone in the tenant is below under **Tenant** (indigo), what concerns the whole server under **Server** (orange, operators only).

## Profile {#profil}

**Display name**, **language** and **time zone** apply to your account on every device: CON10ER switches to the language when you sign in and uses the time zone for times in the interface and in e-mails. “Browser default” follows the browser.

The **picture** is a PNG, JPEG or WebP image up to 256 KB. The server crops it square, scales it to 256 × 256 pixels and stores it again – metadata such as location or camera is not kept. Without a picture CON10ER shows your initials on a fixed colour.

## E-mail address {#e-mail}

You need the address for “Forgot password”, security notices and notifications. On this installation every address belongs to exactly one account.

1. Choose **Change address**, enter the new address and your current password.
2. The new address gets a **confirmation link** (valid 24 hours, works once). The previous address gets a notice.
3. Until you open the link, the **previous address** stays in force. You can withdraw a pending change or send the link again.

While no e-mail delivery is set up, CON10ER stores a first address unconfirmed; you confirm it once an administrator sets up email delivery under Settings › Server › E-mail delivery. Accounts from OIDC or LDAP take the address from the provider (confirmed if the provider confirmed it) and change it there.

## Security {#sicherheit}

Change your **password** here – every other session ends. The **second factor** and your **API tokens** are under Security; **Active sessions** lists every signed-in device with its IP address, and you sign out unknown devices one by one.

## For administrators {#admins}

**Settings › Tenant › Users & roles › Users** shows the addresses of all accounts. When you set an address, the person gets a confirmation link – unless you tick **Treat address as confirmed** because you know for sure it is theirs. Administrators without an address see a hint until they add one or dismiss it.

The AI assistant only reads its own profile and never sees the addresses of other users.
