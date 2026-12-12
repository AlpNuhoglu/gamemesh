# The Postgres backup job's image (phase 2, E2): pg_dump, age and rclone on
# Alpine, and backup.sh. Built, scanned and published by CI with the services
# (as gamemesh-backup), from this directory as its own build context. The
# server's k3s backup (E3) runs the same image for upload.sh, in a pod, so
# the host needs no age or rclone of its own (Ubuntu's are built with
# go1.22.2 and never rebuilt).
#
# pg_dump's major version must match the server's (postgres:16 in the base):
# postgresql16-client. The packages are not pinned to a version: Alpine drops
# superseded ones from its index, so a pin would break the build at the next
# security update; each build takes the current patch, and the image scan
# checks it.
#
# The client has a floor instead, raised when a fix has to be taken: the
# build cache keys on this line, so without a change here a cached layer
# keeps the old package however new the index is (16.15 stayed after
# CVE-2026-116304 was fixed in 16.16). A floor, not a pin, still builds when
# Alpine moves on.
#
# The base image's own packages have floors for the same reason: 3.24.4 is
# still the newest alpine:3.24 and ships busybox 1.37.0-r31 and OpenSSL
# 3.5.9-r0, which the image scan fails on (CVE-2026-140044, CVE-2026-124709,
# CVE-2026-107494; red since the nightly scan of 2026-12-01). busybox-binsh
# follows busybox. Drop these four when the base image's digest moves to one
# that already has the versions.
FROM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk add --no-cache 'postgresql16-client>=16.16' age rclone \
      'busybox>=1.37.0-r32' 'ssl_client>=1.37.0-r32' \
      'libcrypto3>=3.5.10-r0' 'libssl3>=3.5.10-r0'
COPY backup.sh /usr/local/bin/backup
COPY upload.sh /usr/local/bin/upload
# Numeric, so Kubernetes' runAsNonRoot can check it.
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/backup"]
