ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
COPY --from=deps_base data.tar.zst /incoming-base.tar.zst
RUN test -s /incoming-base.tar.zst && \
    mkdir -p /out/data && \
    cp /incoming-base.tar.zst /out/data/base-data.tar.zst && \
    printf 'middle\n' > /out/data/middle.txt && \
    printf 'note\n' > /out/note.txt
FROM scratch AS artifact
COPY --from=build /out /out
