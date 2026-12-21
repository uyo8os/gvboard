# 03　CDN 和单台异机

**用户 → CDN → 异机 Nginx → Gvboard 本机 Nginx → Gvboard**

示例内网地址为异机 `10.0.0.11`、Gvboard 本机 `10.0.0.10`。跨机 HTTP 仅走可信内网，本机 80 端口只放行异机。

## 1. 异机 Nginx 入口

合并到现有入口 `server`，保留原来的 `listen` 和 `server_name`。已有 `location /` 时，直接修改其中的转发配置。

以 Cloudflare 为例。将下面两个示例网段换成[全部实际回源网段](https://www.cloudflare.com/ips/)，每段一行。只允许可信的 CDN 回源，保留用户域名。换用其他 CDN 时，核对厂商提供的用户 IP 和协议头。

**这台 Nginx 的上一跳是 CDN。** 与[用户直连的原版配置](../../deploy/nginx/embedded.conf)相比，`X-Forwarded-For` 只传从 `CF-Connecting-IP` 还原的用户 IP，避免重复追加。`X-Forwarded-Proto` 沿用 [Cloudflare 记录的访客协议](https://developers.cloudflare.com/fundamentals/reference/http-headers/#x-forwarded-proto)，因为 `$scheme` 只能看到 CDN 的回源协议。后面的 Nginx 也沿用这两行。

```nginx
server {
    set_real_ip_from 192.0.2.0/24;
    set_real_ip_from 2001:db8:100::/48;
    real_ip_header CF-Connecting-IP;
    real_ip_recursive off;

    location / {
        proxy_pass http://10.0.0.10:80;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $http_x_forwarded_proto;
        proxy_read_timeout 90s;
    }
}
```

## 2. Gvboard 本机 Nginx

直接连接本机的是异机 Nginx。把 `10.0.0.11` 换成本机看到的实际来源 IP。CDN 的回源网段只填在异机入口。

```nginx
server {
    listen 10.0.0.10:80;

    set_real_ip_from 10.0.0.11;
    real_ip_header X-Real-IP;
    real_ip_recursive off;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $http_x_forwarded_proto;
        proxy_read_timeout 90s;
    }
}
```

## Gvboard 后台和验证

**「可信代理IP段」默认留空。** 最后一跳来自 `127.0.0.1`，Gvboard 默认已信任它。只有移除过这条默认信任时才需要补回 `127.0.0.1`。不用填异机 IP 或 CDN 网段。

在各台 Nginx 服务器上执行 `nginx -t && nginx -s reload`。访问一次未被 CDN 缓存的接口，对照各层 `access_log`，`$remote_addr` 应为同一个用户出口 IP。

[返回配置目录](../Nginx反向代理与真实IP.md)
