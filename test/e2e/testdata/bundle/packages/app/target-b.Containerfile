ARG BASE_IMAGE
ARG KLEPKG_ARTIFACT_PLATFORM
FROM ${BASE_IMAGE} AS build
ARG KLEPKG_ARTIFACT_PLATFORM
ARG KLEPKG_ARTIFACT_ARCH
COPY app.marker /app.marker
COPY --from=deps_middle data/data.txt /incoming-middle-data.txt
COPY --from=deps_middle note/note.txt /incoming-note.txt
RUN test "$(cat /incoming-middle-data.txt)" = "middle" && \
    test "$(cat /incoming-note.txt)" = "note" && \
    test "$(cat /app.marker)" = "app-marker" && \
    mkdir -p "/out/${KLEPKG_ARTIFACT_ARCH}" && \
    printf 'app %s %s %s\n' "$(cat /incoming-middle-data.txt)" "$(cat /incoming-note.txt)" "${KLEPKG_ARTIFACT_PLATFORM}" > "/out/${KLEPKG_ARTIFACT_ARCH}/app.txt"
FROM scratch AS artifact
COPY --from=build /out /out
