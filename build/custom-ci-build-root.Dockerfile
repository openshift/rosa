# ci-operator build root (pipeline:root) for build_root.project_image. See
# guidelines/build-and-ci.md for whether a ci-operator config uses it.
# ci-operator builds a project_image build root from the base branch, so a PR
# that changes this file is not built with it by its own presubmits.
#
# ci-operator clones the repository into pipeline:src on top of this image.
# Do not copy source or warm caches here.
FROM registry.access.redhat.com/ubi10/go-toolset:1.27.4-1796321832
# The pipeline:src build runs clonerefs as the image user to create /go, which
# the go-toolset default user (1001) cannot do.
USER root
# The openshift-ci-security-snyk-scan step (from: src) uses jq and downloads it
# at run time when it is missing. git is already in the base image.
RUN dnf install -y --setopt=install_weak_deps=False --nodocs jq && \
    dnf clean all
# Fail the build unless the bundled Go is go1.27.4, the go.mod toolchain.
# Update the expected version together with the FROM tag.
RUN go_version="$(GOTOOLCHAIN=local go version)" && \
    echo "${go_version}" && \
    case "${go_version}" in \
      "go version go1.27.4 "*) ;; \
      *) echo "expected go1.27.4 from the base image" >&2; exit 1 ;; \
    esac
