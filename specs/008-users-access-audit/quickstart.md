# Quickstart: Validate Users, Access Control and Audit

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root.

## 1. Without a collector

```bash
make test SUITES=unit RUN='Access|Scope|Account|Password|TOTP|Role|Tenant|Audit|OIDC|LDAP'
```

Expected: the matrix covers every row of the tables of API and pages (SC-001); altered records are found, all of them (SC-003).

## 2. A new installation (SC-005)

Start a standalone collector with the configuration of `docs/en/installation/standalone.md` and nothing else, and open its address.

| Do | Must be true |
|---|---|
| Look at the sign-in page | It says which command to run |
| `sudo aztarn collector user create-admin ana` | One password on screen; `grep` finds it in no log or file |
| Sign in | Password, then QR, then recovery codes, then the live panel; under 5 minutes |
| Use the same code again in another browser | Not accepted |
| Sign in with an API token | Only the monitoring screen, and it says why |

## 3. An installation of 007 (SC-006)

Open with this version a state directory with tokens, sessions, saved searches and records of the previous one.

Expected: every token gives the same answers, except media keys (R-15); they are listed without an owner; the audit viewer shows the old records; the normal sessions of tokens go on until the first administrator is ready.

## 4. Two customers (SC-002)

Define two tenants with one trunk each, and replay calls of A, of B, from A to B, and of none.

| As a person of A | Must be true |
|---|---|
| Live panel, search, quality, concurrency, findings | Only calls of A and the shared one, also in the totals |
| The address of a call of B | The same page as for a call that does not exist |
| The shared call | Whole; the trunk of B is "Other trunk" |
| `trunk:` with the name of that of B | No result, no suggestion |
| A search over last month | It says since when there is data |

`make test SUITES=security` does the same over every path.

## 5. What is withdrawn ends (SC-007)

With the live panel open, remove a permission, change a limit, disable the account and revoke a token, one after the other. Expected: the next request is refused, and the panel ends within 5 seconds.

## 6. Leaving

Disable an account: its searches and tokens stay, and it can be enabled again. Delete it: the page says what is lost; the audit still shows its name; its shared searches work.

## 7. The audit (SC-009)

Search the UUID of a call. Expected: who opened it, when and from where. Change one byte of a file, run `aztarn collector audit verify`: it names the file and line, and the viewer shows it.

Stop the database. Expected: signing in, the live panel and the administration of users work, and leave their records.

## 8. Single sign-on

`make test SUITES=integration RUN='OIDC|LDAP'` with the test servers. By hand, with Docker: `go run ./tools/sso-lab` starts a real provider and a real directory, prints the configuration, and removes them at the end.

| Do | Must be true |
|---|---|
| Sign in with a person of a mapped group | Account created with its roles and limits |
| With one of no mapped group | Refused; the audit has the groups that arrived |
| Remove the person from the group | The session ends at the next check, and so do their tokens with LDAP |
| Move the clock of the test 31 days without a sign-in (OIDC) | The tokens of the person do not work; a new sign-in brings them back |
| Stop the provider | Local accounts work; its state is on the page |

## 9. Budgets

```bash
make bench PROFILES='access search quality collector-sustain collector-idle'
```

Expected: under 5 ms on average for the decision, and a search limited to a tenant under 500 ms at p95 (SC-004); 50 sign-ins at once without drops at the sustained load (SC-008); statistics by tenant within 5 % of the space of the calls.
