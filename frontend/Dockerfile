# Сборка статических файлов приложения и их раздача через Nginx.
FROM node:24-alpine AS build
WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .
RUN npm run build

FROM nginx:1.29-alpine AS runtime
COPY --from=build /app/dist /usr/share/nginx/html

FROM runtime AS production
RUN rm /etc/nginx/conf.d/default.conf
ENV FRONTEND_PORT=3000
ENV NGINX_ENVSUBST_FILTER=^FRONTEND_PORT$
COPY nginx.prod.conf.template /etc/nginx/templates/default.conf.template
COPY 15-validate-frontend-port.sh /docker-entrypoint.d/15-validate-frontend-port.sh

FROM runtime AS local
COPY nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 80
