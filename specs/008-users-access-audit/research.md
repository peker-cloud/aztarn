# Research: Users, Access Control and Audit

Decisions behind [plan.md](./plan.md). Measured values come from the development machine (Windows, 4 cores of 2020, and PostgreSQL 16 in a container, 2026-12-28).

## R-01. A user is another identity in the same decision (FR-007, FR-019, D18)

- **Decision**: `access.Identity` gains the kind `user`. `access.Decide` stays the only decision, and API and pages keep declaring their rule in their tables. The permissions and limits of a user are read at each request, as those of a token are today, so a change needs no new sign-in.
- **A token with an owner** has, at each request, the permissions that both have, and the limit of both (R-07). Without an owner it has its own.
- **A token and the own account**: a token with an owner can read `/me`, and cannot create, renew or change anything there. Those actions need the session of a person, which the API accepts since 005. Otherwise a token with few permissions could obtain one with all those of its owner, or outlive its revocation.
- **Rejected**: Writing the permissions into the session (they would be old after a change).

## R-02. Accounts in the state directory (FR-015, 003 FR-005)

- **Decision**: One file `accounts.json` (mode 0600) beside `api-tokens.json` and `sessions.json`: users, roles, mappings and the choice of FR-016. It is written whole, with the atomic replacement that the other files use. The last sign-ins go in `account-use.json`, every five minutes.
- **Why**: Signing in works without the database, both modes behave the same, and the backup already takes the directory. With 2,000 users the file is about 1 MB and changes seldom.
- **Consequence**: 003 FR-005 places accounts and the audit of users in the operational store. It is amended.
- **Rejected**: Tables in PostgreSQL and SQLite (signing in would depend on the database, and every change would exist twice).

## R-03. Passwords (FR-001, SC-008)

- **Decision**: argon2id with 19 MiB, 2 passes and 1 lane (the minimum of OWASP), 16 bytes of salt, 32 of result, written with its parameters so that they can grow: a password that was hashed with older ones is hashed again at the next sign-in.
- **Measured**: 38 ms and 19 MiB for each check. 50 at once, two at a time, take 1.1 s.
- **Bound**: two at a time, so at most 38 MiB. Up to 100 wait, for 5 s at most; then AZ-1702 asks to try again.
- **An account that does not exist**, is disabled or belongs to a provider costs the same work against a fixed hash, and gives the same answer.
- **Common passwords**: an embedded list, only with those of 12 characters or more, since shorter ones are refused anyway. Also refused: the name of the account, and one character or short sequence repeated. The source of the list and its license are checked when it is added.

## R-04. Second factor (FR-002)

- **Decision**: TOTP (RFC 6238) with SHA-1, 6 digits and 30 s, which is what phone applications accept. It is a few lines over the standard library. The previous and the next period are accepted, and the last period used is kept, so that a code never works twice.
- **Enrollment**: the QR is drawn on the server as SVG in the page, with the key as text beside it. Nothing is requested from outside.
- **Recovery**: 10 codes of 80 random bits, kept as SHA-256 and removed when used.
- **The secret is in `accounts.json` in clear**, because the server needs it. A key beside it would protect nothing. The backup names it among its secrets.

## R-05. Steps of a sign-in (FR-002, FR-004, FR-006)

- **Decision**: After the password, a person who still has something to do gets a session of the new kind `setup`, with a life of 15 minutes. It opens only the pages to enter the code, choose a password or enroll, declared in the table as `monitoring` is. When all is done, that session ends and a normal one begins with another secret.
- `session.Owner` already has a kind. The session store asks for the identity by kind and ID, and `generation` (which today tells a renewed token) also grows with a new password or a removed second factor, which ends the other sessions.
- **When permissions grow**, the secret of the session changes with the next page that the person opens.

## R-06. Limits of sign-in (FR-005)

- **Decision**: By account, five free attempts and then a wait of 1, 2, 4… minutes up to `sign_in.lock_max` (15). By address, the limit of failures that 005 has; an address that is over it is refused before its password is hashed, because a hash is made to be expensive and guessing would otherwise keep the processor busy. (A token is cheap to look at, so 004 goes on looking at it first.) Wrong codes count like wrong passwords. Kept in memory: the waits of accounts that exist, which are at most as many as the users and never leave before their time, and apart from them at most 10,000 other names, the oldest one leaving first. With one list, trying many invented names would end the wait of a real account. A restart forgets both.
- A name that does not exist waits in the same way. The answer does not say that there is a wait for that account in particular: it says that sign-in was not accepted and that repeated attempts have to wait.
- The wait only stops new sign-ins. An administrator or `aztarn collector user unlock` ends it.

## R-07. Limits by tenant, trunk and node (FR-009)

- **Decision**: `access.Scope` grows from a list of nodes to three lists. A call is visible when any of its tenants, trunks or nodes is in them. Two limits together (a token and its owner) are kept as two lists that must both allow, never calculated into one, because a tenant and a node cannot be compared.
- **Why it cannot be forgotten**: every reading function already requires a `Scope`, and its zero value allows nothing. `Allows` changes its argument from a list of nodes to the places of a call (`access.Places`: tenants, trunks, nodes), so each place that decides stops compiling until it is adapted.
- **What each limit reaches**:

  | Data | Tenant | Trunk | Node |
  |---|---|---|---|
  | Calls, detail, findings, links, deep search, live | yes | yes | yes |
  | Statistics (R-09) | yes | yes | yes |
  | Traffic outside calls | nothing | nothing | yes |
  | List of nodes | the ones of the tenant | nothing | yes |
  | List of trunks | the ones of the tenant | yes | nothing |

  Traffic outside calls has no trunk, so it cannot be known whose it is. The screens say it.
- **Names of others** (FR-020): for a limited person, a trunk or tenant that is not theirs is answered without its name, with `trunk_hidden` or `tenant_hidden`. A search by such a name finds nothing, as if it did not exist; otherwise trying names would tell which ones there are.
- **Measured** with 2.4 million calls in one day, narrow rows in memory, first 100 results: 1.6 ms for a tenant with 30 % of the calls; 5 to 15 ms for one with 0.1 %, with an index; 111 ms for it, and 219 ms for one without any calls, without an index. The index by tenant exists since 003; `tenant_out` gets the same one. The benchmark measures it with real rows (SC-004).

## R-08. Tenants are definitions (FR-014, FR-020)

- **Decision**: Section `tenants` in the definitions document of 006: name, label, trunks, nodes. It gets for free the validation as a whole (a trunk exists and belongs to one tenant), the refusal of an old version, the preview over recent calls, the audit with the values before and after, the backup and the document in the API. It needs its own permission, as `correlation` does.
- **By call**: the column `tenant` that 003 left for this holds the tenant of the incoming trunk, and a new column `tenant_out` that of the outgoing one when it is a different tenant. Without a trunk of any tenant, `tenant` is that of the node that observed the call first. Set at close together with the trunks, and in the live index whenever they change; a call that leaves a tenant while in progress is reported as ended for its people (002 already carries the row before the change).
- **When a tenant is renamed**, its calls keep the old name. The name is therefore fixed, as that of a trunk, and the label can change.
- **Since when there is data**: the definitions keep when each tenant got its first trunk or node.
- **Constitution IX**: tenants, users and roles are operational data (003 FR-005), not configuration of a binary.

## R-09. Statistics by tenant (FR-021)

- **Decision**: The rows of 006 gain a column `tenant`, empty in those of today. A call with a tenant also counts in four more combinations for each of its tenants: total, by node, by trunk and by destination of that tenant. A limited person reads only those rows.
- **Why not filter the rows by trunk**: a trunk that moved to another tenant would show the statistics of the previous one. Why not one row for each pair of tenants: the most calls at once cannot be added.
- **Counts per minute of 002** (calls today, calls per minute) gain the columns `tenants` and `trunks`, both as the set of the call. A limit adds the rows that share something with it, so each call counts once, whatever the mix. The source address usually decides the incoming trunk, so rows are divided only by the outgoing one: with three possible outgoing trunks for each source, up to three times the rows of calls of today, and never more than one for each call. The limit of combinations of 002 applies; what exceeds it goes to `other`, without tenants or trunks, and a limited person is told that the total is incomplete. **Measured** (T098): 3,000 calls in a minute from 200 sources that reach three outgoing trunks each take 1,088 rows, against 400 without the names.
- **Limits by several trunks, or mixed**: in the views of 006, a call that is in two of them counts twice, and the screen says it (accepted in the review of this plan). With one tenant it counts once.
- **Size**, calculated from 006 R-12: with 50 trunks, 10 nodes, 20 groups and 20 tenants, at most 20 + 50 + 20 × (10 + 20) = 670 more rows per minute, over 781. In the worst case 2.4 % of the space of the calls becomes 4.5 %, close to the 5 % of 006 but under it. **Measured** (T098): the rows of 006 take more than its R-12 calculated, 4.2 % of the space of the calls with PostgreSQL and 3.0 % with SQLite, which is within its SC-009. Those of 20 tenants add 3.4 % and 2.4 %, so with tenants the total passes 5 %. They have a budget of their own (`quality.tenants_size`), because an installation without tenants does not have them. `limits.quality_keys` applies.
- **Rules**: overrides by tenant go after those of the installation and before node and trunk: installation, tenant, node, incoming trunk, outgoing trunk; the last one wins.

## R-10. The audit stays in its files (FR-012, FR-013, FR-025)

- **Decision**: `audit/` and `access/` stay as they are: added to, chained by hash, independent of the database. Users enter as another kind of actor. The viewer and the API read both.
- **Why not a table**, as the draft said: "append-only by the rights of the database" does not exist in SQLite, and in PostgreSQL its owner can change it without a trace. A chain detects it in both, and an action can leave its record while the database does not answer.
- **The newest record**: the chain finds a change in a record by the one that follows it, so the newest one was not covered, and neither was a file cut at its end while the collector was stopped (found in the walk through the quickstart). The file `end` of each directory has the hash of the newest record that is safe on the disk. It is written after the record, in place, so after a power failure it can name an earlier one, which is valid; that no record has its hash is not. When that is so at the start, the next record is chained to the hash in `end`: the difference stays in the files and no later record hides it. A directory of a version before 008 gets its `end` at the first start. A backup does not have it, and a restore begins another.
- **Reading**: from the newest file backwards, only the files of the range; a line is parsed only when its bytes contain what is searched. **Measured**: 256 MiB, the whole default limit, are looked through in 0.4 s in memory. One search at a time for each person, 10 s at most, with a cursor by file and line.
- **The administrative record gets a retention**: today it refuses every action when 256 MiB are full. Its files are divided by month and by size; those older than `storage.retention.audit` (365 days, which exists and had no use yet) are deleted, and at `audit.max_bytes` the oldest one goes. The first record afterwards says which period was deleted and the hash of its end, so that the verification goes on from there.
- **Syslog**: RFC 5424 over UDP, TCP or TLS, off by default. A queue of 10,000 records; what does not fit is counted (`collector_audit_forward_dropped_total`) and reported as an event. The files are the record, syslog is a copy.
- **Who signs in** goes to the access record, as the sessions of 005; what changes accounts goes to the administrative one.

## R-11. OIDC (FR-003, FR-017, FR-018)

- **Decision**: `coreos/go-oidc` and `golang.org/x/oauth2`. Authorization code with PKCE, `state` and `nonce`. The account is `iss` + `sub`.
- **The cookie of the session is `SameSite=Strict`**, so a browser that arrives from the provider does not send it. The state of the sign-in travels in a second cookie, `Lax`, `HttpOnly`, for 10 minutes and only for the callback path. The callback creates the session and answers with a small page that goes on to Aztarn by itself: a redirection would still count as coming from the other site.
- **`sso.public_url`** is configured. It is never taken from the request, because the address of return is part of the security of the protocol.
- **Where the groups are**: in the token of identity; when it does not have them, in the `userinfo` of the provider, whose `sub` must be the same. Without them in either the person has none.
- **Groups during the session**: with a refresh token, every hour, kept only in memory; earlier when the provider says that the token lasts less (`refresh_expires_in`).
- **A refresh that is refused** (`invalid_grant`) says that the sign-in is over, not why: the person may have signed out there. The session ends. The tokens go on until the 30 days, because otherwise signing out there would stop the scripts of a person. Groups that no longer give anything do withdraw the access, tokens included.
- **Without a refresh token**, or after a restart of the collector, the session has the limit of `sso.session_max` (12 h).
- **Tokens of these people**: nothing can be asked to the provider without a session. The account keeps when its groups were last confirmed (a sign-in, or a check during a session), and its tokens stop `sso.token_max_unchecked` (30 days) after it. The account page and the list of tokens say it 14 days before.
- **Trial**: from the page of SSO, an administrator signs in at the provider as anybody they have the password of. The callback shows the groups, roles and limits, and creates neither account nor session.
- **Rejected**: Our own verification of signatures. A mistake there lets anybody in.

## R-12. LDAP (FR-003, FR-017, FR-018)

- **Decision**: `go-ldap/ldap`. Search with a read-only account, exactly one result, and then bind with the password of the person. `ldaps` or StartTLS always; without encryption the configuration is refused.
- **A name that the directory does not know** also makes it check a password, of nobody, so that the time of the answer does not tell it apart.
- **An empty password is refused before asking**: many directories accept it as an anonymous bind and answer that it is right.
- What the person types is escaped in the filter. Identifier: `entryUUID`, or `objectGUID` in Active Directory. Groups by `memberOf`, or by a search in the groups; nested ones in Active Directory by its own rule.
- During a session the groups are read again every hour with the read-only account. The person has to be found again by the identifier and by the filter of the configuration, with any name; and an account that is marked as disabled (`userAccountControl`, `nsAccountLock`, `loginDisabled`, or `pwdAccountLockedTime` without an end) is one that does not come in. The same is done for people without a session who own valid tokens. When the directory does not answer, the time of R-11 counts.

## R-13. New dependencies (Principle XII)

| Module | License | For |
|---|---|---|
| `golang.org/x/crypto` | BSD-3-Clause | argon2id; already present indirectly |
| `golang.org/x/oauth2` | BSD-3-Clause | OIDC |
| `github.com/coreos/go-oidc/v3`, `github.com/go-jose/go-jose/v4` | Apache-2.0 | OIDC |
| `github.com/go-ldap/ldap/v3`, `github.com/go-asn1-ber/asn1-ber` | MIT | LDAP |
| `github.com/Azure/go-ntlmssp`, `github.com/google/uuid` | MIT, BSD-3-Clause | Required by the LDAP module |
| `rsc.io/qr` | BSD-3-Clause | QR of the second factor |

All are accepted by the constitution; `make check` verifies it with the exact versions. Together they add 1.4 MB to a small server program (6.5 to 7.9 MB, stripped).

## R-14. Signing in with a token (FR-016, D24)

- **Decision**: `accounts.json` keeps `token_sign_in`: `until_first_admin` (the start), `monitoring`, `always`. The first change happens by itself when the first administrator finishes the setup; it leaves a record and ends the normal sessions of tokens. An administrator can change it.
- Restoring a backup without accounts keeps today's behavior.

## R-15. Media keys (FR-010)

- **Decision**: In the text that leaves the server, the key of `a=crypto` (after `inline:`) and of `k=` is replaced by `[hidden]`, with a mark in the answer (`keys_hidden`), for those without `audio.listen`. It is done in one function, on the way out of the stored detail, live messages, comparison and deep search included. Also what follows the protocol in `a=key-mgmt` (RFC 4567), which can hold a key. The stored bytes do not change.
- Deep search looks at the text after hiding, for everybody: its results are kept in files, and somebody can lose the permission later. A match says `keys_hidden` when its message has one.
- The word `inline:` is enough, wherever it is: a damaged or folded line must not show a key. What is not a key stays byte by byte.
- Existing tokens with `calls.view_raw` stop seeing keys after the upgrade, which the upgrade notes say. FR-024 keeps their permissions; this is a new one that nobody had.

## R-16. Accounts that leave (FR-029)

- Disabling sets the state and ends sessions, streams and jobs through the same callbacks as revoking a token (`OnEnd`). Tokens with a disabled owner are refused, not revoked.
- Deleting removes the user and revokes the tokens. Shared searches pass to whoever deletes. The records have ID and name, so another person with the same name is a different one.
- The identifiers of deleted and disabled accounts are kept for the merge of a restore, as with tokens (`MergeRestored`).

## R-17. Tests

- **Matrix**: made from the tables of API and pages, as today, now with one identity for each permission and each kind of limit. A row without its expected answer fails the build.
- **Isolation**: a data set where every value of tenant B contains a mark; every path is asked as a person of A, and the mark may not appear in any answer, header or event. Shared calls are asserted apart.
- **Providers**: servers of OIDC and LDAP written in the test kit, which can also answer wrongly. By hand, `tools/sso-lab` starts a real provider and a real directory in containers and removes them; `go test -tags ssolab ./tools/sso-lab` walks through section 8 of the quickstart with them. Tried with Dex 2.44.0, which gives refresh tokens and reads the groups again with each one, and OpenLDAP of the image `osixia/openldap` 1.5.0, over `ldaps://`.
- **Upgrade**: the state directory written by the version of 007 is kept as test data and opened by this one.
- **Fuzzing**: `accounts.json`, the groups of a token of identity, the results of a directory, and the cursor of the audit.
- No golden case is needed: nothing about how calls are read changes. The golden output gains `tenant` only where a case defines one.
