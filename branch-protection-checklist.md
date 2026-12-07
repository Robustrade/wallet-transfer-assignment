# Branch Protection Checklist

Repository administrators should configure these settings in GitHub (Settings → Branches / Rules):

- [ ] Protect `main`.
- [ ] Require a pull request before merging.
- [ ] Require at least one approval, if required by the assignment.
- [ ] Require status checks to pass (`Go CI / test`).
- [ ] Require branches to be up to date before merging, if appropriate.
- [ ] Block force pushes and branch deletion.
- [ ] Add actual CODEOWNERS team/user entries.
- [ ] Configure `SONAR_TOKEN` only if SonarCloud is enabled.

These are GitHub repository settings; adding this checklist does not configure them automatically.
