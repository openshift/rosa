# Changes

## 0.1.31 Dec 17 2026

- ROSAENG-67411 | feat(api): issue AWS IAM cluster tokens
- Simplify cluster upgrade scheduling and catalog configuration
- Implement non-EOL cluster upgrade rules
- Implement and test regional cluster upgrades


## 0.1.30 Dec 14 2026

- ROSAENG-65209 | feat: expose list role policy mapping
- ROSAENG-65209 | feat: move role association to probe-role-association endpoint
- ROSAENG-65209 | feat: unify installer role config to role_policy_mapping endpoint
- ROSAENG-65209 | feat: polishing
- follow k8s resource pattern
- Update module golang.org/x/net to v0.64.0 [SECURITY] (#773)


## 0.1.29 Dec 10 2026

- ROSAENG-75447: feat(api): add operator role discovery endpoint
- ROSAENG-76030: feat: add featuregate resource support Signed-off-by: marcolan018 <llan@redhat.com>
- exposing the etcd backup KMS keys setting as a passthrough parameter


## 0.1.28 Dec 02 2026

- Update module golang.org/x/net to v0.62.0 [SECURITY]
- ROSAENG-65207 | feat: support registry management in v2
- feat: manage default ingress DNS and serving cert for hosted clusters
- chore: bump to k8s 0.37 and pin released openshift/hypershift deps


## 0.1.27 Nov 10 2026

- added more testing of ECR env variables, fixed write-mode of ImageContainerSources


## 0.1.26 Nov 02 2026

- Remove incorrect kubelet association from ClusterConfiguration


## 0.1.25 Oct 29 2026

- feat(api): support HCP custom DNS domains


## 0.1.24 Oct 26 2026

- ROSAENG-68147 | feat(pathbind): support Terraform partial updates


## 0.1.23 Oct 23 2026

- ROSAENG-68195 | refactor: mirror awsplatform spec to curate fields
- ROSAENG-68185 | feat: aws tags cluster/np day2
- ROSAENG-68185 | feat: allow day2 aws tag changes


## 0.1.22 Oct 22 2026

- ROSAENG-65107 | chore: Enable node drain grace period for v2


## 0.1.21 Oct 21 2026

- Rename platform-api to seaplane-api
- Rename ROSA HyperFleet to ROSA Seaplane


## 0.1.20 Oct 16 2026

- feat: add resettable pathbind updates
- ROSAENG-68200 | feat: mark ipv4 subnet as immutable to match hypershift
- ROSAENG-68169 | feat: include imds knob support for nps
- ROSAENG-68177: feat: expose capabilities via mirror type
- ROSAENG-65211 | chore: Enable windowsLI for v2


## 0.1.19 Oct 15 2026

- chore: adjust pathbind templates
- ROSAENG-67909 | feat: identity-flip - client-supplied name + account namespace


## 0.1.18 Oct 13 2026

- ROSAENG-68182 | fix: align custom root volumes with V1
- ROSAENG-65129 | chore: Enable maxUnavailable for v2
- Expose OIDC providers in cluster auth
- [docs-agent] Fix client-pathbinding docs and prettier formatting
- ROSAENG-74297: chore: seed CHANGES.md


## 0.1.17 Oct 08 2026

- Add create and update path bindings for node pool node labels.
