ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
COPY --from=deps_base data/data.txt /incoming-base.txt
RUN test "$(cat /incoming-base.txt)" = "base" && \
    mkdir -p /out && \
    printf 'middle\n' > /out/data.txt && \
    printf 'note\n' > /out/note.txt
FROM scratch AS artifact
COPY --from=build /out /out
