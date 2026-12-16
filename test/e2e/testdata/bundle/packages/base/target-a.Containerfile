ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN mkdir -p /out/data && \
    printf 'base\n' > /out/data/base.txt && \
    printf 'seed\n' > /out/seed.txt
FROM scratch AS artifact
COPY --from=build /out /out
