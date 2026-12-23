FROM nginx:1.28.1-alpine
COPY deploy/nginx/nginx.conf /etc/nginx/nginx.conf
COPY deploy/nginx/api-proxy.inc /etc/nginx/api-proxy.inc
COPY dist/ /srv/
EXPOSE 443
