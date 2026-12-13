# redline post

`redline post` submits the last run's findings to the pull request as one
review. It is the one command that writes to GitHub. Run `redline help post`
for the flags.

By default it reaches GitHub through the `gh` CLI.

## Posting without gh

Some sandboxes may not run `gh` and reach GitHub through a proxy that holds the
token. Setting `REDLINE_GITHUB_API` switches `redline post` (and the pull
request lookup in `redline run --pr N`) to plain HTTP. It then never runs `gh`.

| Variable | Meaning |
| --- | --- |
| `REDLINE_GITHUB_API` | Base address, for example `http://127.0.0.1:8899/github`. A request goes to `<base>/repos/<owner>/<repo>/...`. |
| `REDLINE_GITHUB_TOKEN` | Sent as `Authorization: Bearer <token>`. It is never logged or printed, also not in an error. |
| `REDLINE_GH_LOGIN` | The login the review is posted as. Required in this mode: with no `gh` there is no way to ask GitHub, and post fails with a message naming the variable. |

The requests are REST only, and only these, all under `repos/<owner>/<repo>/`:

- `GET pulls/<n>` for the title, body and head commit
- `GET pulls/<n>/files`, `GET pulls/<n>/comments` and `GET pulls/<n>/reviews`,
  each read with `per_page=100` and `page=N` until a page comes back short
- `POST pulls/<n>/reviews` with event `COMMENT`

`redline run --pr N` and `redline review --run --pr N` also read the pull
request's earlier threads in this mode, with the same two list requests
(`pulls/<n>/comments` and `pulls/<n>/reviews`), so they make no other request.
REST cannot say whether a thread was resolved, so the review is told that this
is not known. The login Redline posted as comes from `REDLINE_GH_LOGIN`; without
it the read fails with a message naming the variable. A snapshot still keeps
the GraphQL reply, which needs `gh` where the snapshot is made.

`--pr` takes a number in this mode. The repository is `--repo OWNER/NAME`, else
the pull request URL the session recorded, else the `origin` remote read with
`git`. A response that is not 2xx is an error showing the status and the
first 300 bytes of the body.

`feedback` and `dispositions` still need `gh`.
