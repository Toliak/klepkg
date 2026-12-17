ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN mkdir -p /out && \
    printf 'base\n' > /out/data.txt && \
    printf 'seed\n' > /out/seed.txt
FROM scratch AS artifact
COPY --from=build /out /out
