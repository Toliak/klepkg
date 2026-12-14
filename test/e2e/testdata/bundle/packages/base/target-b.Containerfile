ARG BASE_IMAGE
FROM ${BASE_IMAGE}
RUN mkdir -p /out/data && \
    printf 'base\n' > /out/data/base.txt && \
    printf 'seed\n' > /out/seed.txt
