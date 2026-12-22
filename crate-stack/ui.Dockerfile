FROM node:24.21.0-alpine
WORKDIR /app
RUN chown node:node /app
USER node
COPY --chown=node:node package.json package-lock.json ./
COPY --chown=node:node bin/ bin/
RUN npm ci --no-audit --no-fund
COPY --chown=node:node public/ public/
CMD ["npm", "start", "--", "--host", "0.0.0.0", "--strictPort"]
