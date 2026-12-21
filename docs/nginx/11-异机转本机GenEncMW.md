# 11　异机反代到本机 GenEncMW

**用户 → 异机 Nginx → Gvboard 本机 Nginx → 本机 GenEncMW → Gvboard**

**Gvboard 后台「可信代理IP段」默认留空。** 只在本机 Nginx 的 `set_real_ip_from` 填异机的实际来源 IP。

示例中异机是 `10.0.0.11`，Gvboard 本机是 `10.0.0.10`。跨机 HTTP 走可信内网，本机 80 端口只放行异机。3000 和 8080 只允许同机服务访问。

## 1. 异机 Nginx 入口

用户直连异机，不加 RealIP 三行。沿用现有入口的监听和域名设置。[原版七行](../../deploy/nginx/embedded.conf)只改 `proxy_pass`，指向 Gvboard 本机 Nginx。

```nginx
server {
    location / {
        proxy_pass http://10.0.0.10:80;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 90s;
    }
}
```

## 2. Gvboard 本机 Nginx

只信任异机 `10.0.0.11` 传来的 `X-Real-IP`。还原后，`$remote_addr` 已是用户 IP，直接转发这个值，避免重复追加。协议沿用异机记录的 `$http_x_forwarded_proto`。

本机 Nginx 把请求发给 3000 上的 GenEncMW。多写一行 `X-Forwarded-Host $host`，因为 GenEncMW 会改写 `Host`，需要另存用户访问的域名。

```nginx
server {
    listen 10.0.0.10:80;

    set_real_ip_from 10.0.0.11;
    real_ip_header X-Real-IP;
    real_ip_recursive off;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $http_x_forwarded_proto;
        proxy_read_timeout 90s;
    }
}
```

上面按加密接口专用域名编写。如果同一域名还提供普通页面或节点接口，异机的配置不变。本机保留[第 01 篇](01-单台异机.md)中直达 8080 的 `location /`，把这里转给 3000 的部分改为 `location ^~ /enc/`。`proxy_pass` 的端口后不加斜杠，保留 `/enc/` 前缀。

## 3. 本机 GenEncMW

在现有 `.env` 中核对以下四项，保留密钥。解密后直接发给 Gvboard 的 8080 端口。不要填回本机 Nginx 的 80 端口，否则请求会再次进入中间件。

```dotenv
PORT=3000
PATH_PREFIX=/enc
API_PREFIX=/api
BACKEND_API_URL=http://127.0.0.1:8080
```

`PATH_PREFIX` 与前端的加密路径一致，`API_PREFIX` 与 Gvboard 的 `api.prefix` 一致。修改后重启 GenEncMW。

## 4. Gvboard 后台和验证

假设用户 IP 是 `203.0.113.8`，本机 Nginx 发出的 `X-Forwarded-For` 只有 `203.0.113.8`。GenEncMW 转发时追加连接来源，Gvboard 收到 `203.0.113.8, 127.0.0.1`。

[Gvboard 默认信任回环地址](../../internal/config/config.go)。[真实 IP 解析器](../../internal/realip/realip.go)从右向左跳过 `127.0.0.1`，取到 `203.0.113.8`。后台不用填异机 IP。如果移除过默认信任，补回 `127.0.0.1`。

**注意域名。** GenEncMW 直连 8080 时，Gvboard 收到的 `Host` 是 `127.0.0.1:8080`，原域名保存在 `X-Forwarded-Host`。直接读取 `Host` 的功能可能生成带本机地址的链接，例如[按请求生成的站点地址](../../internal/httpx/response.go)。如果要求 Gvboard 收到原始 `Host`，可在 GenEncMW 后按[第 10 篇](10-本机GenEncMW转81.md)增加本机 81 恢复域名。

两台服务器分别执行 `nginx -t && nginx -s reload`。用配套前端发一次加密请求，核对两层 Nginx 的 `access_log` 和 Gvboard 请求日志，三处应显示同一个用户出口 IP。

[返回配置目录](../Nginx反向代理与真实IP.md)
