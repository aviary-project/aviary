# The source code of the packages of Debian and Alpine in the images of a release. The GPL and
# the LGPL, which many of them are under, ask to offer it beside the programs. It is that of
# the versions that the images list: the build fails if one is not found.
#
# The tools run on the platform of the build, and the lists come from the images of each. Where
# those are the same, the sources are gathered once.
FROM aviary-supervisor:dev AS supervisor
FROM aviary-runner:dev AS runner
FROM aviary-app:dev AS app
FROM aviary-harness-codex:dev AS harness

FROM --platform=$BUILDPLATFORM aviary-harness-codex:dev AS debian-list
USER root
COPY --from=supervisor /var/lib/dpkg/status.d /supervisor
COPY --from=harness /var/lib/dpkg/status /harness/
# A package names in Built-Using what is compiled into it whose license asks for the source.
# Only that of rustc, which is large, does not.
RUN mkdir /packages && \
    find /supervisor -type f ! -name '*.md5sums' -exec sed --separate '$a Status: install ok installed\n' {} + > /packages/status && \
    [ -s /packages/status ] && \
    for list in /harness /packages; do \
        dpkg-query --admindir=$list --show --showformat '${source:Package} (= ${source:Version}), ${Built-Using}, ' || exit 1; \
    done > /packages/sources && \
    sed 's/, */\n/g' /packages/sources | sed -n 's/^\([^ ]*\) (= \(.*\))$/\1 \2/p' | grep -v '^rustc ' | sort -u > /PACKAGES

FROM --platform=$BUILDPLATFORM aviary-harness-codex:dev AS debian
USER root
RUN apt-get update && apt-get install --yes --no-install-recommends devscripts
WORKDIR /sources/debian
COPY --from=debian-list /PACKAGES .
# Debian's archive has only the newest version of a package. Its snapshots, from which debsnap
# gets the source, have every one. debsnap does not tell of a file that it could not get, but
# gets it when it runs again.
RUN xargs --max-lines=1 --max-procs=4 sh -c ' \
        to=$0_${1#*:}; \
        for try in 1 2 3; do \
            debsnap --force --destdir "$to" "$0" "$1" && dscverify --nosigcheck "$to"/*.dsc && exit; \
            sleep 10; \
        done; \
        echo "The source of $0 $1 was not found" >&2; exit 1' < PACKAGES

FROM --platform=$BUILDPLATFORM aviary-app:dev AS alpine-list
USER root
COPY --from=app /lib/apk/db/installed /app
COPY --from=runner /lib/apk/db/installed /runner
RUN for list in /app /runner; do \
        awk -v RS= -v FS='\n' '{ \
            for (i = 1; i <= NF; i++) of[substr($i, 1, 1)] = substr($i, 3); \
            if (of["L"] ~ /[GM]PL/) print of["o"], of["c"] \
        }' $list > /found && [ -s /found ] && cat /found >> /packages || exit 1; \
    done && sort -u /packages > /PACKAGES

FROM --platform=$BUILDPLATFORM aviary-app:dev AS alpine
USER root
RUN apk add --no-cache abuild
WORKDIR /sources/alpine
COPY --from=alpine-list /PACKAGES .
# A package lists the commit of Alpine's package tree that it was built from. That has its
# build script and patches, and names the archives that they go with, with their checksums.
# The tree is from its mirror on GitHub: Alpine's GitLab refuses GitHub's machines.
RUN mkdir /aports && archive=https://distfiles.alpinelinux.org/distfiles/v$(cut -d . -f 1,2 /etc/alpine-release) && \
    while read -r package commit; do \
        wget -q -O - "https://github.com/alpinelinux/aports/archive/$commit.tar.gz" | \
            tar -xz -C /aports --strip-components 2 "aports-$commit/main/$package" && cp -r "/aports/$package" . && \
        (cd "/aports/$package" && SRCDEST=/sources/alpine/$package DISTFILES_MIRROR=$archive abuild -F fetch verify) || exit 1; \
    done < PACKAGES

FROM scratch
COPY <<EOF /README
The source code of the packages of Debian and Alpine in the images of the same release of
Aviary.

debian/ has their source packages, which dpkg-source --extract unpacks.

alpine/ has their directories of Alpine's package tree, aports, with the build script
APKBUILD and the archives that it names. It has only the packages under the GPL, the LGPL or
the MPL.

PACKAGES in each lists the versions, or the commits of aports.
EOF
COPY --from=debian /sources /
COPY --from=alpine /sources /
