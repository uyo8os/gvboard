# 06　CDN 和异机 GenEncMW

**用户 → CDN → 异机 Nginx → 异机 GenEncMW → Gvboard 本机 Nginx → Gvboard**

示例内网地址为异机 `10.0.0.11`、Gvboard 本机 `10.0.0.10`。跨机 HTTP 仅走可信内网，本机 80 端口只放行异机。

## 1. 异机 Nginx 入口

以下 `server` 只展示需要合并的内容，入口的监听和域名设置沿用现有配置。

**使用 Cloudflare 时，下面的 15 个 IPv4 网段和 7 个 IPv6 网段只填在异机入口。** 每个网段写一行 `set_real_ip_from`，`real_ip_header` 和 `real_ip_recursive` 各写一次。部署时对照 [Cloudflare 官方列表](https://www.cloudflare.com/ips/)核对更新。

在防火墙限制该入口只接受可信的 CDN 回源，并让 CDN 保留用户访问的域名。换用其他 CDN 时，替换全部网段，并核对厂商提供的用户 IP 头和协议头。

**这台 Nginx 的上一跳是 CDN。** 与[用户直连的原版配置](../../deploy/nginx/embedded.conf)相比，`X-Forwarded-For` 只传从 `CF-Connecting-IP` 还原的用户 IP，避免重复追加。`X-Forwarded-Proto` 沿用 [Cloudflare 记录的访客协议](https://developers.cloudflare.com/fundamentals/reference/http-headers/#x-forwarded-proto)，因为 `$scheme` 只能看到 CDN 的回源协议。后面的 Nginx 也沿用这两行。

GenEncMW 会改写 `Host`，所以用 `X-Forwarded-Host` 另存原域名。下例假设该入口只接收加密接口请求。若还提供普通页面或节点接口，保留原有 `location /`，将下面这段写成 `location ^~ /enc/`。

```nginx
server {
    # Cloudflare IPv4
    set_real_ip_from 173.245.48.0/20;
    set_real_ip_from 103.21.244.0/22;
    set_real_ip_from 103.22.200.0/22;
    set_real_ip_from 103.31.4.0/22;
    set_real_ip_from 141.101.64.0/18;
    set_real_ip_from 108.162.192.0/18;
    set_real_ip_from 190.93.240.0/20;
    set_real_ip_from 188.114.96.0/20;
    set_real_ip_from 197.234.240.0/22;
    set_real_ip_from 198.41.128.0/17;
    set_real_ip_from 162.158.0.0/15;
    set_real_ip_from 104.16.0.0/13;
    set_real_ip_from 104.24.0.0/14;
    set_real_ip_from 172.64.0.0/13;
    set_real_ip_from 131.0.72.0/22;

    # Cloudflare IPv6
    set_real_ip_from 2400:cb00::/32;
    set_real_ip_from 2606:4700::/32;
    set_real_ip_from 2803:f800::/32;
    set_real_ip_from 2405:b500::/32;
    set_real_ip_from 2405:8100::/32;
    set_real_ip_from 2a06:98c0::/29;
    set_real_ip_from 2c0f:f248::/32;

    real_ip_header CF-Connecting-IP;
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

## 2. 异机 GenEncMW

在现有 `.env` 中核对以下四项。解密后发往 Gvboard 本机 Nginx，`API_PREFIX` 与 Gvboard 的 `api.prefix` 一致。保留原密钥，限制 3000 仅供同机访问，改完重启 GenEncMW。

```dotenv
PORT=3000
PATH_PREFIX=/enc
API_PREFIX=/api
BACKEND_API_URL=http://10.0.0.10:80
```

## 3. Gvboard 本机 Nginx

直接连接本机的是异机上的 GenEncMW。把 `10.0.0.11` 换成本机看到的实际来源 IP。CDN 的回源网段只填在异机入口。

GenEncMW 把 `Host` 改成了 `10.0.0.10:80`。这一跳用 `$http_x_forwarded_host` 取回入口保存的域名。

```nginx
server {
    listen 10.0.0.10:80;

    set_real_ip_from 10.0.0.11;
    real_ip_header X-Real-IP;
    real_ip_recursive off;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_x_forwarded_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $http_x_forwarded_proto;
        proxy_read_timeout 90s;
    }
}
```

## Gvboard 后台和验证

**「可信代理IP段」默认留空。** 最后一跳来自 `127.0.0.1`，Gvboard 默认已信任它。只有移除过这条默认信任时才需要补回 `127.0.0.1`。不用填异机 IP 或 CDN 网段。

在各台 Nginx 服务器上执行 `nginx -t && nginx -s reload`。用配套前端发一次加密请求，对照各层 `access_log`，`$remote_addr` 应为同一个用户出口 IP。

[返回配置目录](../Nginx反向代理与真实IP.md)
