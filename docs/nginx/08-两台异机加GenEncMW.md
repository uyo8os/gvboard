# 08　两台异机串联，异机 1 运行 GenEncMW

**用户 → 异机 2 Nginx → 异机 1 Nginx → 异机 1 GenEncMW → Gvboard 本机 Nginx → Gvboard**

示例内网地址为异机 2 `10.0.0.12`、异机 1 `10.0.0.11`、Gvboard 本机 `10.0.0.10`。跨机 HTTP 仅走可信内网，内部端口只放行上一台代理。

## 1. 异机 2 Nginx 入口

合并到现有入口 `server`，保留原来的 `listen` 和 `server_name`。已有 `location /` 时，直接修改其中的转发配置。

用户直连，不加 RealIP 三行。沿用[原版配置](../../deploy/nginx/embedded.conf)的 `$proxy_add_x_forwarded_for` 和 `$scheme`，分别追加连接 IP、记录用户访问的协议。

```nginx
server {
    location / {
        proxy_pass http://10.0.0.11:80;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 90s;
    }
}
```

## 2. 异机 1 Nginx

异机 1 只信任异机 2 的实际来源 IP `10.0.0.12`，从它发送的 `X-Real-IP` 还原用户 IP。

GenEncMW 会改写 `Host`，所以用 `X-Forwarded-Host` 另存原域名。下例假设该入口只接收加密接口请求。若还提供普通页面或节点接口，保留原有 `location /`，将下面这段写成 `location ^~ /enc/`。

**从这一层开始**，`X-Forwarded-For` 只传还原后的 `$remote_addr`，避免重复追加用户 IP。`X-Forwarded-Proto` 沿用入口的值，避免内部 HTTP 覆盖用户的 HTTPS。

```nginx
server {
    listen 10.0.0.11:80;

    set_real_ip_from 10.0.0.12;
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

## 3. 异机 1 GenEncMW

在现有 `.env` 中核对以下四项。解密后发往 Gvboard 本机 Nginx，`API_PREFIX` 与 Gvboard 的 `api.prefix` 一致。保留原密钥，限制 3000 仅供同机访问，改完重启 GenEncMW。

```dotenv
PORT=3000
PATH_PREFIX=/enc
API_PREFIX=/api
BACKEND_API_URL=http://10.0.0.10:80
```

## 4. Gvboard 本机 Nginx

直接连接本机的是异机 1 上的 GenEncMW。把 `10.0.0.11` 换成本机看到的实际来源 IP。这里不用再填异机 2 的 IP。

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

**「可信代理IP段」默认留空。** 最后一跳来自 `127.0.0.1`，Gvboard 默认已信任它。只有移除过这条默认信任时才需要补回 `127.0.0.1`。不用填异机 IP。

在各台 Nginx 服务器上执行 `nginx -t && nginx -s reload`。用配套前端发一次加密请求，对照各层 `access_log`，`$remote_addr` 应为同一个用户出口 IP。

[返回配置目录](../Nginx反向代理与真实IP.md)
