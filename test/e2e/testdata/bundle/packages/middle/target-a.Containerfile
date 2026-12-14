ARG BASE_IMAGE
FROM ${BASE_IMAGE}
COPY deps/base/data /incoming-base
RUN test "$(cat /incoming-base/base.txt)" = "base" && \
    mkdir -p /out/data && \
    cp /incoming-base/base.txt /out/data/base.txt && \
    printf 'middle\n' > /out/data/middle.txt && \
    printf 'note\n' > /out/note.txt
