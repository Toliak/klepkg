ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
COPY app.marker /app.marker
COPY --from=deps_middle data.tar.zst /incoming-middle.tar.zst
COPY --from=deps_middle note/note.txt /incoming-note.txt
RUN test -s /incoming-middle.tar.zst && \
    test "$(cat /incoming-note.txt)" = "note" && \
    test "$(cat /app.marker)" = "app-marker" && \
    mkdir -p /out/data && \
    cp /incoming-middle.tar.zst /out/data/middle-data.tar.zst && \
    cp /incoming-note.txt /out/data/note.txt && \
    printf 'app\n' > /out/data/app.txt && \
    printf 'target-b\n' > /out/data/target.txt
FROM scratch AS artifact
COPY --from=build /out /out
