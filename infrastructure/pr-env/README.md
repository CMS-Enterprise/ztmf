# Per-PR environment root

One instance of this root per open PR (ztmf-misc#341, epic ztmf-misc#321). It reads dev's cluster, ALB, listener, VPC, and Okta client by name and creates only per-PR resources: a three-container Fargate task (API, Postgres sidecar, nginx frontend), a one-task service, a target group, one ALB listener rule with CMS login, a 7-day log group, two SSM SecureStrings, and two roles. State is keyed per repo and PR in the dev state bucket, so it never touches the dev root's state. The workflows in ztmf-misc#342 and #343 drive it; the commands below are the manual equivalent.

```shell
cd infrastructure/pr-env
terraform init -reconfigure \
  -backend-config=bucket=ztmf-terraform-state-use1-dev \
  -backend-config=key=pr/ztmf/123 \
  -backend-config=region=us-east-1
terraform apply -auto-approve \
  -var repo=ztmf -var pr_number=123 \
  -var api_image_tag=pr-ztmf-123-abc1234 -var ui_image_tag=ui-def5678
terraform output url        # https://dev.ztmf.cms.gov/pr/ztmf/123/
terraform destroy -auto-approve -var repo=ztmf -var pr_number=123 \
  -var api_image_tag=pr-ztmf-123-abc1234 -var ui_image_tag=ui-def5678
```

`repo` is `ztmf` or `ui` and picks the URL path and the ALB priority band (10000+n or 20000+n), so ztmf#123 and ui#123 coexist. `api_image_tag` names an image in `ztmf/api-pr`, either the PR's own `pr-ztmf-<n>-<sha>` or the `main-<sha>` test-target build a ui PR runs; every image there carries the empire seed, and the root rejects anything else. `ui_image_tag` is an image in `ztmf/ui` from the ztmf-ui Dockerfile, `pr-ui-<n>-<sha>` or `ui-<sha>`. The environment authenticates at the ALB with the dev Okta client, then the frontend uses a bearer token for `test_user_email` (default Grand Moff Tarkin) minted inside the task from the per-environment HS256 secret.

## Cognito sign-in for demos

`-var auth_provider=cognito` swaps the Okta login for a Cognito user pool owned by this environment (`cognito.tf`), so people without CMS accounts can sign in. The workflow sets it when the PR carries the `pr-env:cognito` label. In this mode:

- The pool holds one test user per entry in `cognito_users` (default: one seeded user per role), sharing one password. The workflow sets it from the `PR_ENV_DEMO_PASSWORD` repo secret (`cognito_password`; at least 16 characters with a lowercase letter, an uppercase letter, a number, and a symbol), so the people running a demo know it without dev account access; with the secret unset the root generates one. Either way it is stored in the SSM SecureString named by `terraform output cognito_password_parameter`. Nobody can sign themselves up.
- The pool's hosted sign-in page is public, so the root attaches the CMS regional baseline web ACL (`RegSamQuickACLEnforcingV2`) to the pool. CMS cloud provides the ACL in the account; the root only associates it, and destroying the environment removes the association.
- The API reads the ALB's `x-amzn-oidc-data` header instead of the frontend's bearer token, verifies it against the ALB's regional key, pins the issuer to this pool (`AUTH_OKTA_ISSUER`), and resolves the person by email to their seeded `users` row and role.
- The frontend signs its built-in `config.js` token with its own key, which the API does not hold, so that token cannot authenticate.
- The ALB session lasts 7 days under a cookie named for the environment, apart from dev's Okta session on the same host.
- Signing out in the app does not end the Cognito session. Switch roles with a separate private window per user.

Demo PRs that must sit idle longer than the reaper's 7-day TTL also carry `pr-env:keep`, which stretches it to 15 days (see below).

Prerequisites in the dev root: `pr_env_enabled = true` (the `/pr/*` CloudFront behavior and the `ztmf/api-pr` and `ztmf/ui` ECR repos), and the `ztmf_github_actions_pr_env` role (`../iam-github-pr-env.tf`), whose ARN is the `PR_ENV_ROLEARN` secret in both repos. That role can manage only per-PR resources: anything the root creates that is not named `pr-*`, `ztmf-pr-*` or `ztmf_pr-*`, kept under `/ztmf/pr/`, or tagged `ztmf-pr-env` needs a matching change to its policy. Debug a live environment with `aws ecs execute-command --cluster ztmf --task <id> --container ui --interactive --command sh` (or `postgres`) or from the `/ztmf/pr-<repo>-<n>` log group. The `api` image is distroless and has no shell, so pass a binary directly as `--command` there.

The task runs the CrowdStrike Falcon container sensor in all three containers (`falcon_enabled`, default true; see `../modules/falcon-sensor`), and has 2048 MiB instead of 1024 as headroom for the sensor process running inside each container. Check a live environment's sensor with ECS Exec. This prints an agent ID once the sensor is connected, and works in all three containers (`--container api`, `ui` or `postgres`):

```bash
aws ecs execute-command --cluster ztmf --task <id> --container api --interactive \
  --command "/tmp/CrowdStrike/rootfs/lib64/ld-linux-x86-64.so.2 --library-path /tmp/CrowdStrike/rootfs/lib64 /tmp/CrowdStrike/rootfs/bin/falconctl -g --aid"
```

It goes through the sensor's bundled loader because `ui` and `postgres` are Alpine (musl) images, where running `falconctl` directly fails with "no such file".

## Reaper and fleet alarm

Teardown on PR close is the primary cleanup. `scripts/pr-env-reaper.sh`, run nightly at 07:00 UTC by `.github/workflows/pr-env-reaper.yml` (ztmf-misc#344), is the backstop for both repos: it destroys any `pr/<repo>/<n>` environment whose PR is closed or has had no deploy for 7 days (the TTL; the next push rebuilds it and the PR gets a comment saying so; a PR labelled `pr-env:keep` gets 15 days instead of 7, so a forgotten demo still goes; both limits are set in the workflow as `TTL_DAYS` and `KEEP_TTL_DAYS`), deletes that PR's images, and retires its `pr-<repo>-<n>` GitHub Environment. It also retires any `pr-*` environment whose PR is closed, and reports what it cannot fix: a destroy that failed twice, a `pr-*` ECS service with no state key, and an open PR's state key with no running service. Findings or a failed run go to one tracking issue in ztmf-misc titled "pr-env reaper: orphaned environments or a failed run".

Preview a run from a workstation, changing nothing:

```shell
AWS_PROFILE=ztmf-dev-ro scripts/pr-env-reaper.sh --dry-run
```

Or dispatch the workflow with `dry_run`, or with `force_failure` to exercise the tracking issue.

The reaper reaps and files the tracking issue with one token, `PR_ENV_REAPER_TOKEN`, a fine-grained PAT on ztmf, ztmf-ui and ztmf-misc, so it cannot report that token failing. `scripts/pr-env-token-preflight.sh` checks the token against all three repos before anything else. Within 14 days (`TOKEN_WARN_DAYS`) of the token's expiry, it writes a warning that the workflow's Report step posts to the tracking issue on each run. A refusal from ztmf or ztmf-ui fails the preflight, so Reap is skipped, since it needs both. A refusal from ztmf-misc alone does not: Reap does not use ztmf-misc, so it still cleans up, and the job's last step fails the run. The tracking issue cannot be updated in that case, so the failed run, and the scheduled-workflow failure email to whoever last edited the workflow, are the only signs of it.

Independent of GitHub, the dev root's `ztmf-pr-env-task-count-dev` alarm (`infrastructure/monitoring-pr-env.tf`) pages the ztmf-alarms topic when more than `pr_env_max_environments` (10) pr-env tasks run for 10 minutes.
