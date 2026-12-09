FROM node:26-bookworm-slim

WORKDIR /app
COPY server.mts ./

ENV SIDECAR_HOST=0.0.0.0
EXPOSE 8081

USER node
CMD ["node", "--experimental-strip-types", "server.mts"]
