ARG BASE_IMAGE
FROM ${BASE_IMAGE}
COPY app.marker /app.marker
COPY deps/middle/data /incoming-middle
COPY deps/middle/note /incoming-note
RUN test "$(cat /incoming-middle/base.txt)" = "base" && \
    test "$(cat /incoming-middle/middle.txt)" = "middle" && \
    test "$(cat /incoming-note/note.txt)" = "note" && \
    test "$(cat /app.marker)" = "app-marker" && \
    mkdir -p /out/data && \
    cp -a /incoming-middle/. /out/data/ && \
    cp /incoming-note/note.txt /out/data/note.txt && \
    printf 'app\n' > /out/data/app.txt && \
    printf 'target-a\n' > /out/data/target.txt
