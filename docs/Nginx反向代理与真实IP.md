# Nginx 反向代理与真实 IP

按请求路径选一篇。**入口沿用已有的监听端口、域名和证书。** 每篇第一个 `server` 只列出要合并的内容，不要另建一个没有 `listen` 的入口。

| 配置 | 请求路径 |
|---|---|
| [01　单台异机](nginx/01-单台异机.md) | 用户 → 异机 Nginx → Gvboard 本机 Nginx → Gvboard |
| [02　异机入口转同机 81](nginx/02-异机443转81.md) | 用户 → 异机入口 Nginx → 异机 Nginx 81 → Gvboard 本机 Nginx → Gvboard |
| [03　CDN 和单台异机](nginx/03-CDN和单台异机.md) | 用户 → CDN → 异机 Nginx → Gvboard 本机 Nginx → Gvboard |
| [04　异机运行 GenEncMW](nginx/04-异机加GenEncMW.md) | 用户 → 异机 Nginx → 异机 GenEncMW → Gvboard 本机 Nginx → Gvboard |
| [05　异机 GenEncMW 转同机 81](nginx/05-GenEncMW转81.md) | 用户 → 异机入口 Nginx → 异机 GenEncMW → 异机 Nginx 81 → Gvboard 本机 Nginx → Gvboard |
| [06　CDN 和异机 GenEncMW](nginx/06-CDN和GenEncMW.md) | 用户 → CDN → 异机 Nginx → 异机 GenEncMW → Gvboard 本机 Nginx → Gvboard |
| [07　两台异机串联](nginx/07-两台异机.md) | 用户 → 异机 2 Nginx → 异机 1 Nginx → Gvboard 本机 Nginx → Gvboard |
| [08　两台异机串联，异机 1 运行 GenEncMW](nginx/08-两台异机加GenEncMW.md) | 用户 → 异机 2 Nginx → 异机 1 Nginx → 异机 1 GenEncMW → Gvboard 本机 Nginx → Gvboard |
| [09　本机入口转本机 81](nginx/09-本机443转81.md) | 用户 → 本机入口 Nginx → 本机 Nginx 81 → Gvboard |
| [10　本机 GenEncMW 转本机 81](nginx/10-本机GenEncMW转81.md) | 用户 → 本机入口 Nginx → 本机 GenEncMW → 本机 Nginx 81 → Gvboard |
| [11　异机反代到本机 GenEncMW](nginx/11-异机转本机GenEncMW.md) | 用户 → 异机 Nginx → Gvboard 本机 Nginx → 本机 GenEncMW → Gvboard |

## 原作者的七行配置

[不分离部署](../deploy/nginx/embedded.conf)和[分离部署的 API](../deploy/nginx/separated.conf)使用相同的七行。用户直接访问这台 Nginx，再转给本机 Gvboard 时，按原版写即可。

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 90s;
}
```

## 多一层代理，哪两行需要变？

| 当前 Nginx 收到的请求 | `X-Forwarded-For` | `X-Forwarded-Proto` |
|---|---|---|
| 用户或节点直连 | `$proxy_add_x_forwarded_for` | `$scheme` |
| 上一跳是可信代理，当前层已用 RealIP 还原用户 IP | `$remote_addr` | `$http_x_forwarded_proto` |

以用户通过 HTTPS 访问入口、入口通过 HTTP 转给本机为例。用户 IP 是 `203.0.113.8`。

- **入口沿用原版。** 入口将用户的连接 IP[追加到转发头](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#var_proxy_add_x_forwarded_for)。如果用户没带转发头，发出的值就是 `203.0.113.8`。此时 `$scheme` 是 `https`。
- **本机先还原 IP。** 本机从可信入口的 `X-Real-IP` 读到 `203.0.113.8`，此时 `$remote_addr` 已是用户 IP。再追加就变成 `203.0.113.8, 203.0.113.8`。[Gvboard 的 Resolve](../internal/realip/realip.go) 从右向左读取，找到第一个不在可信代理列表内的 IP 后，左边还有地址就会计入可疑统计。因此这里直接传 `$remote_addr`。
- **本机保留原协议。** 此时 `$scheme` 是内部连接的 `http`。用 `$http_x_forwarded_proto` 才能把入口记录的 `https` 交给 Gvboard。第 03、06 篇由 [Cloudflare 写入访客协议](https://developers.cloudflare.com/fundamentals/reference/http-headers/#x-forwarded-proto)，第一台 Nginx 就按第二行处理。

这些示例都让各层 Nginx 的访问日志记录用户 IP。若不启用 RealIP，改由 Gvboard 解析整条转发链，应保留原版的 `$proxy_add_x_forwarded_for`，并按[部署文档第 3.1 节](部署文档.md)配齐实际经过的可信代理。

## 其他几行

- `proxy_pass` 填下一跳地址。普通反代保持 `Host $host`。需要保留用户指定的端口时，在仍能收到原始域名的各层用 `$http_host` 替换 `$host`。
- GenEncMW 转发时会把 `Host` 改成后端地址。进入它之前用 `X-Forwarded-Host` 保存域名。如果后面还有 Nginx，就用 `Host $http_x_forwarded_host` 恢复一次。第 11 篇直连 Gvboard，原域名只保存在 `X-Forwarded-Host`。普通节点接口走对应的普通反代链路。
- [`proxy_http_version 1.1;`](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_http_version) 和 [`proxy_read_timeout 90s;`](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_read_timeout) 各层保持原版。90 秒是两次读取上游响应之间的等待上限。

## 哪一层要写 RealIP 三行

| 谁直接连接当前 Nginx | `set_real_ip_from` 填什么 | `real_ip_header` 读什么 |
|---|---|---|
| 用户或节点 | 不加 RealIP 三行 | 直接使用连接 IP |
| 同机 Nginx 或 GenEncMW | `127.0.0.1` | `X-Real-IP` |
| 异机 Nginx 或 GenEncMW | 当前服务器实际看到的上一跳来源 IP | `X-Real-IP` |
| CDN | 厂商公布的全部可信回源网段，每段一行 | 厂商提供的用户 IP 头，例如 [Cloudflare 的 `CF-Connecting-IP`](https://developers.cloudflare.com/fundamentals/reference/http-headers/#cf-connecting-ip) |

[第 03 篇](nginx/03-CDN和单台异机.md)和[第 06 篇](nginx/06-CDN和GenEncMW.md)都列出了 Cloudflare 的 IPv4 和 IPv6 回源网段。按这两篇配置时，只在直接接收 Cloudflare 请求的 Nginx 填写这些网段，Gvboard 后台无需重复填写。

示例只读取单个 IP，统一用 [`real_ip_recursive off;`](https://nginx.org/en/docs/http/ngx_http_realip_module.html)。不要信任 `0.0.0.0/0` 或 `::/0`。`set_real_ip_from` 只决定信任谁提供的 IP，访问限制要在防火墙另设。

## 使用前核对

- **地址**　将示例内网 IP 换成实际地址。内部监听地址和端口由对应服务独用。跨机 HTTP 只用于可信内网或加密隧道。公网回源请保留已验证的 HTTPS 连接。
- **后台**　第 01～10 篇由本机 Nginx、第 11 篇由本机 GenEncMW 连接 `127.0.0.1:8080`，Gvboard 的「可信代理IP段」默认留空。若使用容器或其他地址，核对应用看到的直接来源，只补充实际受控的代理地址。
- **验证**　重载后核对同一次新请求。若某一层开始记录 `127.0.0.1` 或异机 IP，检查该层信任的来源与上一层发出的 `X-Real-IP`。
