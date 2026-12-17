# Changelog

## [0.9.0] - 2026-12-17

- Login and password as an alternative to a PAT, for each product separately:
  `ATL_JIRA_USER` + `ATL_JIRA_PASSWORD`, `ATL_CONF_USER` + `ATL_CONF_PASSWORD`
  (HTTP Basic). With both set, that product's token is not used. A login without
  a password (or the other way round) leaves the product unconfigured, and no
  request is sent.
- The password is sent until the first refusal only: 401, or 403 with
  `X-Seraph-LoginReason` `AUTHENTICATED_FAILED` / `AUTHENTICATION_DENIED`
  (CAPTCHA), stops all further requests of that product until restart, with a
  message on what to fix. Several wrong passwords in a row turn on a CAPTCHA and
  may lock a domain account; a bulk action would otherwise send dozens. A 403 on
  an object without the Seraph header is a normal "no permission" and does not
  stop anything. Token login is unchanged.
- The start line shows the login method and the login; the password only as
  "set / not set".
- `.mcpb`: fields `conf_user`, `conf_password`, `jira_user`, `jira_password`
  (passwords are sensitive).
- README: login and password, its drawbacks.

## [0.8.0] - 2026-11-26

- `conf_label` removes labels: `remove` [] next to `labels` [] (both can be
  passed in one call). The current labels are read first: a label that is
  already set is not added again, a label that is not on the page is not
  removed, and the answer lists both. Removal is
  `DELETE /rest/api/content/{id}/label?name=...`, one request per label; if one
  fails, the answer says which labels were already removed.
- `conf_label` supports `dryRun` (or `dry_run`): current labels and what
  would be added and removed, without writing.
- A label in both `labels` and `remove` and a non-numeric `id` are refused
  before any request.

## [0.7.0] - 2026-11-25

- Confluence page templates (Space tools -> Templates). Read: `conf_templates`
  (`space`; without it, global templates) and `conf_template` (`id`, `format`
  storage by default or text, `find`, `offset` as in `conf_page`). Write:
  `conf_template_patch` (`id`, `operations` and `dryRun` as in `conf_patch`)
  and `conf_template_update` (`id`, full `body`). Name, description, space and
  labels of the template are kept. Templates have no versions, so a write
  replaces the body without a conflict check: run `dryRun` first.
- The template REST path is detected on the first call: `/rest/api/template`,
  then `/rest/experimental/template`.
- `ATL_WRITE_SPACES` applies to templates; a global template is not written
  while the list is set. The shrink guard (`allow_shrink`) works as for pages.

## [0.6.0] - 2026-11-23

- `conf_patch` - edit a Confluence page by fragments, without sending the
  whole body through the chat: `id`, `operations: [{oldString, newString,
  occurrence}]` over the storage format. The server reads the current body and
  version itself, applies the operations in order (each on the result of the
  previous one) and writes `version + 1`. A fragment must be unique, otherwise
  the call is refused with the number of matches; `occurrence` (from 1) picks
  one. Nothing is written unless every operation applies. On a version
  conflict (HTTP 409) the page is read again and the edit applied once more,
  then refused. `dryRun: true` shows the context around every replacement
  without writing. The answer gives the final version and the number of
  operations applied. Made for pages of hundreds of KB (registers, long
  tables) where `conf_update` with the full body is impractical.

## [0.5.0] - 2026-11-11

- `jira_dashboards` - favourite dashboards, or search by name with `text`.
- `jira_dashboard` - the gadgets of a dashboard with their settings. Titles
  stored as `-041E-0442...` are decoded; for Rich Filters gadgets the rich
  filter and smart filter ids are shown with their names.
- `jira_rich_filter` - a rich filter of the Rich Filters for Jira Dashboards
  app: base filter with its JQL, quick, dynamic and smart filters with the JQL
  of every clause, views and their columns. `text` searches rich filters by
  name. The standard Jira API does not show any of this.
- `jira_jql_time` - how long Jira takes to count each query (`jql`, `jqls`) or
  each clause of a rich filter on top of its base filter (`rich_filter`,
  optional `smart_filter`). Queries run one by one with the same 40 s budget as
  bulk actions; `start_at` continues. A dashboard whose gadgets time out
  usually has one ScriptRunner subquery (`linkedIssuesOf`, `subtasksOf`) over
  the whole Jira: this action finds it in one call.

## [0.4.2] — 2026-11-09

- `jira_worklog_update` — edit your own worklog: time, start, comment. The server
  reads the worklog and the current user first and refuses someone else's
  worklog before any write. Until now a wrong worklog could only be fixed in
  the Jira UI.
- `adjust_estimate` for `jira_worklog_add` and `jira_worklog_update`: `auto`
  (Jira reduces the remaining estimate, the default), `leave`, or `new` with
  `new_estimate`. A lead's overhead hours on someone else's issue should not
  always eat the developer's remaining estimate.
- `conf_page` reads large pages in parts: `offset` — from which character, the
  answer names the next offset; `find` — fragments around every match (an issue
  key, or a change colour like `rgb(255,0,0)` in `storage`). A 110 KB spec used
  to be cut at 60 000 characters with no way to read the rest.
- `jira_bulk_update` compares array fields (components, versions) the way Jira
  returns them. Before, `components` from the arguments never matched the stored
  value, so a repeated call rewrote the same components.
- Issue links (`issuelinks` in `jira_search`) are shown in one line —
  `[id] parent ERP-1 | status | summary` — instead of ~1.5 KB of JSON each.

## [0.4.1] — 2026-11-09

- Bulk actions have a time budget of 40 s. The client waits for an answer about
  a minute: a 22-issue update over VPN wrote everything but its answer came too
  late. Now the action stops in time and lists the issues it did not reach;
  repeating the same call skips what is already done.
- Compact container fields in `jira_search` and `jira_issue`: `worklog` is shown
  as a per-person summary, `comment` as a count. Other object fields lose
  `self`, `avatarUrls` and `iconUrl` and are cut at 1000 characters. One issue's
  worklog used to take about 10 KB of links and avatars.

## [0.4.0] — 2026-11-09

- Jira bulk actions in `atl_write`:
  - `jira_bulk_update` — one field change for a list of issues (`keys`) or a JQL
    selection, up to 50 issues per call. Same fields as `jira_update`.
  - `jira_bulk_transition` — one status change for a list or a JQL selection.
  - `dry_run=true` shows "was → will be" (for transitions: where the transition
    is available) and sends no writes.
  - Issues that already have the target value or status are skipped, so a call
    can be repeated safely. An error on one issue does not stop the rest; the
    answer lists every issue with its result.
  - All checks run before the first write: key format, the 50-issue limit
    (also for JQL), the project whitelist for every issue in the selection,
    keys that were not found.
- `jira_transition` shares the transition lookup with the bulk action.
- First public release: module path `github.com/osipovgoga33/atl-mcp`, English
  README, CI and release workflows.

## [0.3.1] — 2026-10-07

- `format=text` for Confluence: a table row is one line with cells separated by
  `|`; the status macro is shown as `[статус: …]`, macro parameters do not leak
  into the text; users on a page are shown by name.
- `jira_status_times`: when there is no resolution date but the status is final,
  the time is counted up to the transition into it, not up to today.
- TLS: separate `ATL_CONF_INSECURE_TLS` / `ATL_JIRA_INSECURE_TLS`, `ATL_CA_FILE`
  (PEM/DER, added to the system roots), a hint in the certificate error.

## [0.3.0] — 2026-10-07

- Wide Jira coverage: projects, fields, create metadata (Jira 9+ and the old API),
  transitions, history, time in status, worklogs, watchers, users, filters,
  Agile (boards, sprints, issues), Dev Info, Service Desk (queues, SLA),
  attachment downloads for Jira and Confluence.
- Jira writes: create, update, transition, assign, comment edit, worklog,
  links, remote links, attachments, watchers, sprints, backlog, versions.
- Jira project whitelist. Attachment file names are sent in UTF-8 like browsers do.

## [0.2.0] — 2026-10-07

- Confluence attachments, comments, page move.

## [0.1.0] — 2026-10-07

First version: Confluence and Jira read (issue, JQL), page create and update with
version control and a shrink guard, labels, Jira comment, space whitelist.
