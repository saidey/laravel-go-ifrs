# Security

## Required repository settings

Use a branch ruleset on this personal public repository. GitHub reserves the
**Require workflows to pass before merging** rule for organization or enterprise
rulesets. [GitHub workflow rules](https://docs.github.com/en/enterprise-cloud@latest/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-workflows-to-pass-before-merging)

1. **Bootstrap one reviewed PR.** Confirm that `main` is the default branch.
   Merge the reviewed [scan workflow](.github/workflows/secrets.yml),
   [scanner](scripts/scan-secrets.sh), and `.github/CODEOWNERS` together before
   requiring the check. Hold other merges until step 4 is complete. In
   `.github/CODEOWNERS`, assign trusted GitHub users with write access to each
   of these patterns:

   ```text
   /.github/workflows/ @maintainer
   /scripts/scan-secrets.sh @maintainer
   /.github/CODEOWNERS @maintainer
   ```

   Replace `@maintainer` with the actual GitHub handle or handles. GitHub uses
   the base branch's CODEOWNERS for review requests, and authors cannot approve
   their own PRs. For changes to these paths, arrange for a listed code
   owner other than the PR author to review. [GitHub code owners](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners) · [GitHub PR reviews](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/reviewing-proposed-changes-in-a-pull-request)

2. **Protect `main`.** Under **Settings → Rulesets → Rulesets**, select
   **New ruleset → New branch ruleset**. Name it `Protect main` and set
   enforcement to **Active**. Under **Target branches**, click **Add a target**
   and include the default branch (`main`). Leave **Bypass list** empty,
   including for administrators and Apps. Enable these rules and click **Create**:

   - **Require a pull request before merging** with **Required approvals** set
     to **1**, **Require review from Code Owners**, and **Dismiss stale pull
     request approvals when new commits are pushed**.
   - **Block force pushes** and **Restrict deletions**.

   [GitHub ruleset setup](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository) · [GitHub ruleset options](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets)

3. **Bind the required check to its publisher.** Once `trusted-secrets-scan`
   has passed in this repository within the last seven days, edit the same
   ruleset. Enable **Require status checks to pass before merging**, add
   `trusted-secrets-scan`, select **GitHub Actions** as its expected source,
   and enable **Require branches to be up to date before merging**. Save and
   verify the source in the rule. Avoid **Any source**, which accepts results
   from other publishers. [GitHub required check sources](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-status-checks-to-pass-before-merging) · [GitHub required check troubleshooting](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)

   Selecting GitHub Actions binds the check to the publisher. Any Actions
   workflow using the same check name can report a result from that publisher.
   Code-owner approval protects the workflow and scanner on `main`. Before
   each merge, open the check's details and verify the workflow path
   (`.github/workflows/secrets.yml`), event (`pull_request_target`), and scanned
   commit (the current PR head, shown in the scanner log). [GitHub check names and sources](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches) · [GitHub PR workflow events](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request_target)

4. **Validate on two fork PRs targeting `main`.** Open both PRs without
   merging them.

   - In the clean PR, add a comment to a workflow file to exercise code-owner
     review. Confirm that the PR needs approval and the required scan passes
     from the configured source. After code-owner approval, confirm the PR
     is eligible to merge. Push another harmless change and confirm GitHub
     requires a fresh check and approval.
   - In a separate fork branch, create this synthetic fixture, commit it, and
     open the second PR. The scanner matches the test assignment and suppresses
     its contents.

     ```sh
     printf '%s%s%s\n' 'password = "' 'SYNTHETIC-ONLY-NOT-A-REAL-SECRET' '"' > secret-scan-test.txt
     ```

     Confirm that the required check from the configured source reports failure
     for the current PR revision and that the merge box shows the check blocking
     merge. Close both test PRs after verification.

   Use the GitHub Actions source only after the clean PR passes and the
   synthetic PR is blocked as described. Keep merges on hold if the expected
   source is unavailable or either validation fails.
   [GitHub check evaluation by commit](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks#required-check-needs-to-succeed-against-the-latest-commit-sha)

   If validation fails, a dedicated trusted GitHub App is the stronger option.
   Require its check by name and select the App as the expected source. The
   App must verify the trusted workflow result for the exact PR revision and
   report it on the head or test-merge SHA GitHub evaluates. Repeat both fork
   PR validations before resuming merges. [GitHub required check sources](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-status-checks-to-pass-before-merging)

5. **Keep the merge queue off.** GitHub merge queues require an organization
   repository. If the repository moves to an organization, leave the queue
   disabled until the trusted scan handles `merge_group` and has been validated
   on queued merges. [GitHub merge queue](https://docs.github.com/en/enterprise-cloud@latest/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)

## Limits

These settings gate updates to `main` on review and required checks. A
compromised owner account or a token that can edit repository rules can change
the settings themselves. The GitHub Actions publisher check also leaves the
workflow identity to the maintainer to verify.
