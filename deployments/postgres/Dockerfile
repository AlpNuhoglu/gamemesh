# The database's image: the official postgres:16.16-alpine with the security
# fixes Alpine has published since that image was built. Built, scanned and
# published by CI with the services (as gamemesh-postgres), from this
# directory as its own build context.
#
# Why an image of our own: the official image is rebuilt rarely (its packages
# were last installed on 2026-11-18), and a fix that Alpine has in its index
# does not reach it until then. Its libxml2 stayed at 2.13.9-r2 through seven
# findings, each accepted in .trivyignore.yaml for two weeks at a time, two of
# them reachable by whoever can run SQL; busybox and OpenSSL followed on
# 2026-12-01. Same server, same Alpine, same musl (so the same collation and
# the same data directory): only the packages named below are newer.
#
# Floors, as in the backup image and for the same reason: the build cache keys
# on the line, so a fix is taken by raising its floor here, and a floor the
# index cannot meet fails the build. busybox-binsh follows busybox. Drop a
# floor when the base image's digest moves to one that already has the
# version.
#
# The manifest, docker-compose and the integration tests name this image by
# digest, not by the commit it was built from: the database restarts when its
# image changes, so that has to be a change someone makes, not something
# every deploy does. CI publishes an image for each commit of main all the
# same (gamemesh-postgres:<sha>); the one that runs is the one whose digest
# deployments/k8s/base/postgres.yaml pins. To take a fix: raise the floor
# here, merge, and move the pinned digest in a second change
# (docs/deployment.md, "The database image"). The scan of the pinned image
# (scan-third-party) says when that is due.
#
# Dependabot bumps the base's tag and digest; the major version stays 16 (a
# new major needs a dump and restore, and pg_dump in the backup image has to
# match it).
#
# The tag names the Alpine release. The plain 16.16-alpine tag follows the
# newest Alpine: since 2026-12-10 it is a 3.25.0 build, with another musl
# (1.2.6-r7; this digest has 1.2.6-r3), so a digest bump under that tag would
# have changed the Alpine the data directory was made on without the pull
# request saying so. With the release in the tag, a new digest is a 3.24
# build, and a move to 3.25 is a tag change that can be read and decided.
FROM postgres:16.16-alpine3.24@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d
RUN apk add --no-cache \
      'libxml2>=2.13.9-r5' \
      'busybox>=1.37.0-r32' 'ssl_client>=1.37.0-r32' \
      'libcrypto3>=3.5.10-r0' 'libssl3>=3.5.10-r0'
# The official image starts as root, and its entrypoint then hands over to the
# postgres user with gosu. This one starts as that user (70 in the Alpine
# build), so nothing runs as root and gosu is never executed, whoever starts
# the image; the manifest asked for uid 70 already. The entrypoint takes the
# non-root path for this: it skips the chown of the data directory, which a
# new volume gets from the image (owned by 70) and an existing one got on its
# first start. Numeric, so Kubernetes' runAsNonRoot can check it.
USER 70:70
