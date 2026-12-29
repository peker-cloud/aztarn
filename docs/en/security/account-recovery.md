---
title: Account recovery
section: 9
status: complete
---

# Account recovery

What to do when somebody cannot sign in. Each of these actions leaves a record in the [audit log](audit-log.md).

| What was lost | What to do |
|---|---|
| The password | An administrator opens the account in **Access** and chooses **Give a new one-time password**. It shows a password that works once, for 24 hours |
| The phone, with a recovery code | Enter a recovery code instead of the code of the phone. Each works once. Then replace the second factor in **My account** |
| The phone and the recovery codes | An administrator opens the account and chooses **Remove the second factor**. If a role requires it, the person adds another at the next sign-in |
| Nothing, but the account waits after wrong attempts | Wait up to 15 minutes, or an administrator ends the wait |
| The last administrator | The command below, on the server |

Before giving somebody a password, make sure of who asks for it: by a call to a number that you know, or in person.

## On the server

```bash
sudo aztarn collector user recover ana
```

It works for any local account, also the last administrator. It gives a one-time password, removes the second factor, enables the account and ends its wait. The sessions of the account end. The next sign-in asks for a new password, and for a second factor if a role requires it.

If nobody is left who was an administrator, create another one:

```bash
sudo aztarn collector user create-admin luis
```

Whoever is root on the server, or belongs to the group of the admin socket, can do this. Keep that group as small as that of root.

## If a password or a phone was stolen

1. Disable the account in **Access**, or with `sudo aztarn collector user disable ana`. Its sessions, live panels and deep searches end at once.
2. Look at what was done with it: both records have the name, the address and the time.
3. Remove the second factor and give a new password, and enable the account.

A person who only suspects it can sign out everywhere else and change the password in **My account**.

## The clock

The codes of a phone depend on the time. When the codes of everybody are refused, look at the clock of the server: `timedatectl` says whether it is synchronized. A difference of up to 30 seconds is accepted.

## After restoring a backup

The accounts come back as they were in the backup. Over an installation that still has its state directory, accounts that it knows as disabled or deleted stay so. Nobody stays signed in. See [Backup and restore](../operations/backup-and-restore.md).
