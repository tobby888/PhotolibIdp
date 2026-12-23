# PhotolibIdp

PhotolibIdp 是 PhotoLib 与 Deplyt 等配套服务的统一身份认证与访问准入中心（IdP）。

- **职责边界**：PhotolibIdp 负责集中管理成员账号生命周期（创建、启停、重置密码、删除）、注册码发放与注册申请审核、应用注册（生成 `clientId` 与 `clientSecret`、配置回调 URL）、以及**账号是否有权访问某应用服务**的准入控制；各应用内部的业务细粒度权限（如 PhotoLib 的权限组、校区与图库可见范围）由各应用自行管理。
- **登录页**　桌面端左侧仅展示 ASCII 蝴蝶动画，右侧为登录表单，手机端改为上下布局。启用系统的「减少动态效果」时，蝴蝶保持静止。背景和动画均随前端打包。管理员可在控制台设置普通登录页标题下的标语。
- **单二进制打包**：后端采用 Go 编写，前端采用 Svelte 5 + Vite 编写，构建时将 `webui/dist` 静态资源直接嵌入 Go 二进制可执行文件中。

---

## 构建与本地验证

需 Go 1.26 与 Node 22+：

```sh
npm --prefix frontend ci
npm --prefix frontend test
npm --prefix frontend run build
go test -race -timeout 25m ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o photolib-idp .
```

MySQL 集成测试读取环境变量 `IDP_TEST_MYSQL_DSN`。用隔离的测试实例运行，例如
`IDP_TEST_MYSQL_DSN='root:测试密码@tcp(127.0.0.1:3306)/' go test -race -timeout 25m ./...`。
测试账号需能创建和删除数据库。每个测试创建独立的随机库，结束时只清理自己成功创建的库。未设置该变量时跳过 MySQL 集成测试，GitHub Actions 会启动 MySQL 8.0 运行这些测试。

---

## 安装与 systemd 服务配置

```sh
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin photolib-idp
sudo install -d -m 0755 /opt/photolib-idp
sudo install -m 0755 photolib-idp /opt/photolib-idp/photolib-idp
sudo install -o root -g photolib-idp -m 0640 .env.example /opt/photolib-idp/.env
sudoedit /opt/photolib-idp/.env
sudo install -m 0644 photolib-idp.service /etc/systemd/system/photolib-idp.service
sudo systemctl daemon-reload
sudo systemctl enable --now photolib-idp
curl -fsS http://127.0.0.1:8090/healthz
```

### `.env` 配置项说明

| 配置 | 用途 |
| --- | --- |
| `IDP_LISTEN_ADDR` | 本地监听地址，默认 `127.0.0.1:8090`，供同机 Caddy 或 Nginx 反向代理转发。 |
| `IDP_PUBLIC_URL` | PhotolibIdp 的对外 HTTPS 源地址，例如 `https://auth.example.com`。 |
| `IDP_STATE_DIR` | 原 JSON 文件和 MySQL 切换标记所在目录。systemd 默认使用 `/var/lib/photolib-idp`，其他环境默认使用 `data`。 |
| `IDP_MYSQL_DSN` | MySQL 连接串，填写后启动时自动建表并导入旧数据。留空的旧部署仍使用本地文件。 |
| `IDP_GEOIP_DB` | 可选的本地 GeoIP2 / GeoLite2 City `.mmdb` 文件路径。留空时使用内置国家及地区库。 |
| `IDP_ADMIN_USERNAME` | 首次启动且尚无管理员时创建的初始管理员账号，默认 `admin`。 |
| `IDP_ADMIN_DISPLAY_NAME` | 初始管理员显示姓名，默认 `系统管理员`。 |
| `IDP_ADMIN_PASSWORD` | 初始管理员密码，首次启动自动创建管理员后可清空。 |
| `IDP_ADMIN_EMAIL` | 可选，初始管理员邮箱。 |
| `IDP_MAIL_URL` | PhotolibMail 地址，同机部署填 `http://127.0.0.1:8092`（明文 HTTP 仅允许回环地址，其他地址须为 HTTPS）。用于发送注册邮箱验证码与找回密码链接。 |
| `IDP_MAIL_TOKEN` | 在 PhotolibMail「接入应用」为 PhotolibIdp 签发的 API Token（应用标识 `photolib-idp`，允许模板 `idp.*`）。与 `IDP_MAIL_URL` 同时留空则不接入邮件，此时无法注册、也无法通过邮箱找回密码。 |

---

## MySQL 部署与自动迁移

建议使用 MySQL 8.0.19 或更新版本。服务使用 InnoDB、utf8mb4 和 [Go MySQL 驱动的 DSN 格式](https://github.com/go-sql-driver/mysql#dsn-data-source-name)。身份数据仍由单个服务进程管理，会话、OAuth 令牌、验证挑战与风控状态保存在内存中。请勿并行启动多个写实例或在运行期间直接修改身份表。

1. **停服并备份**。保留原 `IDP_STATE_DIR`，确认原 `idp-state.json` 在该目录下。首次连接空库且找不到原文件时，服务会当作全新安装处理。
2. **准备专用数据库和账号**。同机部署可参考下列 SQL，替换密码。使用远程数据库时请配置校验证书的 TLS 连接，例如在 DSN 后追加 `?tls=true`。

   ```sql
   CREATE DATABASE photolib_idp CHARACTER SET utf8mb4;
   CREATE USER 'photolib_idp'@'127.0.0.1' IDENTIFIED BY '替换为独立随机密码';
   GRANT CREATE, SELECT, INSERT, UPDATE, DELETE ON photolib_idp.* TO 'photolib_idp'@'127.0.0.1';
   ```

3. **在服务的 `.env` 中填写连接串，启动新版本**。务必保护 `.env`，不要将实际密码提交到仓库。

   ```dotenv
   IDP_MYSQL_DSN='photolib_idp:替换为独立随机密码@tcp(127.0.0.1:3306)/photolib_idp'
   ```

4. **核验迁移结果**。服务自动建表，按旧文件的 `schemaVersion` 应用升级规则，以一个事务写入设置、ID 序列、账号（含软删除记录和密码哈希）、应用和权限、注册码、注册申请及已有的本地登录日志。可在数据库中执行以下查询，将各项数量与原文件核对，再用旧账号登录，确认应用准入和日志。

   ```sql
   SELECT schema_version, revision, next_user_id, next_app_id, next_code_id, next_application_id FROM idp_state;
   SELECT (SELECT COUNT(*) FROM idp_users) AS users_count,
          (SELECT COUNT(*) FROM idp_apps) AS apps_count,
          (SELECT COUNT(*) FROM idp_registration_codes) AS codes_count,
          (SELECT COUNT(*) FROM idp_registration_applications) AS applications_count,
          (SELECT COUNT(*) FROM idp_login_logs) AS login_count;
   ```

导入失败时数据事务回滚，已创建的空表可直接重用。先修复连接、权限或文件错误，再重启。若业务表已有记录但没有初始化元数据，程序拒绝合并。初始化完成后以 `idp_state` 中的记录为准，后续启动只读 MySQL，不重复导入、不修改原文件。目录中的 `idp-mysql.enabled` 防止误删 DSN 或接入空库后回退到旧账号。请同时备份数据库和状态目录。旧 JSON 是切换前的快照，**切换后产生的数据只能从 MySQL 恢复**。

## 登录日志与 CSV

管理员在 **登录日志** 中按完整账号（区分大小写）、成功或失败、起止日期筛选，点击 **查询** 后可 **导出 CSV**。日期包含首尾两天，列表和导出都按北京时间显示到秒，最新记录在前。导出包含当前条件的所有页，使用带 BOM 的 UTF-8 和 CRLF 换行，可能被表格软件识别为公式的文本会加制表符前缀。

| 字段 | 含义 |
| --- | --- |
| 账号和登录结果 | 记录已通过同源检查、IP 限流和请求解密的密码登录尝试。匹配账号后保存用户 ID 和当时的账号名。验证失败时若未检查账号，或账号无法识别，显示“未识别”。不会保存输入的邮箱、密码、验证载荷、Cookie 或令牌。 |
| 登录时间、IP 和地点 | 保存 UTC 时间，按客户端 IP 离线估算网络出口的地点。只信任回环代理覆盖的 `X-Real-IP`。本机、内网和未命中分别标注，代理或 VPN 可能影响估算。 |
| 浏览器指纹摘要 | 使用独立的持久化密钥对浏览器摘要和 User-Agent 计算 HMAC。点击可展开完整摘要。缺少有效指纹时留空。不会保存原始特征、User-Agent 或设备摘要。相同指纹无法证明是同一个人。 |
| 人机验证与难度 | 分别记录已通过、未通过或免验。难度取自服务端签发并绑定的 ALTCHA 挑战。免验或找不到对应挑战时 CSV 的难度列留空。 |

日志写入失败时服务记录错误，成功登录必须先写入审计才能签发会话。MySQL 模式的日志独立保存在 `idp_login_logs`，不会随身份数据更新重写。请按组织的保留期限安排归档和清理，妥善保护备份和 CSV。本地兼容模式在 `idp-login-logs.json` 中保留最近 1,000 条，首次切换 MySQL 时一并导入。旧版本从未记录的登录历史无法补录。

管理员接口 `GET /api/v1/login-logs` 每页 30 条，将响应中的 `nextBefore` 作为下一页的 `before`。导出接口 `GET /api/v1/login-logs/export.csv` 忽略分页参数。两者均支持 `username`、`status=success|failure`、`from=YYYY-MM-DD` 和 `to=YYYY-MM-DD`。

内置国家及地区数据由 [iploc](https://github.com/phuslu/iploc) 提供，随依赖版本更新。This product includes IP2Location LITE data available from [IP2Location](https://www.ip2location.com/). 如需省市信息，配置本地 [GeoLite2 City 或 GeoIP2 City](https://github.com/oschwald/geoip2-golang) 数据库，更新文件后重启。查询优先使用中文地名，无匹配时回退到国家或地区。服务不会将 IP 发给第三方。

## 密码请求保护与升级

**前后端需一起升级。** 登录策略、ALTCHA 挑战、登录、首次改密、个人改密、注册申请、申请和检查邮件重置链接、确认重置、管理员创建账号及重置密码都只接受加密请求。先构建前端，再将其嵌入 Go 二进制一起发布，已打开的页面需刷新。明文或失效的加密请求返回 `400 INVALID_PASSWORD_REQUEST`。现有 bcrypt 密码哈希和应用 OAuth 接口保持兼容。

### 动态 ALTCHA 验证

登录页通过同源 `POST /api/v1/auth/login-policy` 查询是否需要勾选「我不是机器人」。仅当服务端明确返回 `required: false` 时才隐藏验证框。登录仍需正确的账号和密码。已有会话直接授权不受影响。

| 场景 | PBKDF2/SHA-256 基础 `cost` | 免验条件 |
| --- | ---: | --- |
| 新设备、缺少指纹或设备 Cookie 失效 | 10,000 | 必须验证 |
| 已识别设备登录 | 5,000 | 同账号连续成功 3 次后，下次有 50% 概率免验，5 次起为 75% |
| 首次改密、申请重置邮件、提交新密码、管理员重置 | 10,000 | 每次单独验证 |

- **失败提档**　按最近 15 分钟统计。IP 或设备指纹累计失败 3 / 6 次，浏览器指纹累计失败 6 / 12 次，分别加 5,000 / 10,000。取三个维度的最大加值，总成本最高 20,000。密码校验失败会撤销当前设备信任。登录表单的隐藏字段 `website` 应留空，填入内容会在校验密码前被拒绝，已通过验证或获得免验的尝试记 3 次失败。
- **常用设备**　正常登录成功后轮换有效期 30 天的随机 `Secure`、`HttpOnly` 设备 Cookie。浏览器和设备摘要须同时匹配。免验还要求账号和上次一致、IP 未变、IP 和设备在窗口内无失败、浏览器失败不足 6 次。每次成功登录只抽样一次，刷新不会重抽，提交时服务端重新判断并原子消耗资格。使用初始密码登录不会建立信任。改密、重置、停用和删除账号会撤销该账号的设备信任。
- **一次性验证**　勾选时通过 `POST /api/v1/auth/altcha-challenge` 申请有效期 2 分钟的 ALTCHA v2 签名挑战。用途 `login`、`initial`、`reset-request`、`reset`、`admin-reset` 分别对应登录、首次改密、发邮件、确认重置和管理员重置。挑战绑定浏览器 Cookie、会话、IP、指纹和用途。服务端先核对工作量证明、签名、时效和当前最低难度，再处理密码或发送邮件。无效、过期或重复使用的凭证返回 `400 INVALID_ALTCHA`。组件和 Web Worker 均由本站提供。
- **设备指纹**　基础特征包括平台、逻辑处理器数、内存档位、触摸点数、屏幕尺寸和色深。浏览器支持时，还会读取设备型号、移动端标记、CPU 架构和位数，以及 WebGPU 提供的显卡信息。缺少 WebGPU 适配器信息时，尝试通过 WebGL 查询厂商和渲染器，无需绘图或读取像素。
- **存储配额**　仅使用 `navigator.storage.estimate()` 返回的本站配额估算值，按最接近的 2 的幂分档，减少小幅波动的影响。配额由浏览器决定，无法代表物理磁盘容量。指纹不包含磁盘序列号、文件或已用空间。
- **兼容性**　新增的异步查询并行执行，每项最多等待 300 毫秒。某项被拒绝或超时时，继续使用其余特征。同一页面复用首次生成的摘要，保证登录策略、验证挑战和提交使用一致的指纹。设备特征或浏览器隐私设置变化后，可能需要重新验证。
- **隐私与存储**　浏览器在本地按站点分别计算浏览器特征（User-Agent、语言和时区）和设备特征的 SHA-256 摘要。只随加密请求提交摘要，不上传硬件明细，不把摘要放入 URL、请求头或本地存储。服务端用进程随机密钥计算 HMAC，浏览器摘要还会结合请求的 User-Agent。指纹可能重复或被伪造，仅作风险信号。风控记录只在内存中保留，最多 32,768 个失败记录键、16,384 个已识别设备。服务重启后需重新建立信任，挑战和提交必须到达同一实例。

### 密码提交

- **浏览器要求**　通过与 `IDP_PUBLIC_URL` 一致的 HTTPS 地址访问，启用 Cookie 和 Web Crypto。加密失败时页面停止提交。服务返回一年期 HSTS，CSP 禁止浏览器原生表单提交。请确保代理不缓存挑战、页面或认证响应，日志不记录请求体、Cookie 和令牌。
- **一次性挑战**　每次提交前，浏览器向 `POST /api/v1/auth/password-challenge` 申请临时公钥和随机挑战。挑战有效期 60 秒，与 HttpOnly 浏览器 Cookie 及申请时的会话绑定。私钥仅驻留在服务进程内存中，匹配的挑战在解密前即被消耗，服务重启后失效。挑战和提交请求必须到达同一实例。
- **混合加密**　浏览器将表单按 1 KiB 分块填充，使用 RFC 9180 HPKE（P-384、HKDF-SHA384、AES-256-GCM）加密，绑定站点源、HTTP 方法、路径和挑战编号。请求体仅含 `challengeId` 与 `ciphertext`。HTTPS 仍负责认证站点、保护脚本和公钥的来源，以及保护 Cookie 和响应。
- **临时密码回传**　管理员创建账号或重置密码时，浏览器生成一次性 P-384 密钥对，将公钥 `replyKey` 放入加密请求。服务端用 HPKE 加密随机生成的密码，仅返回 `encryptedInitialPassword` 密文，由本次请求的浏览器解密展示。请在关闭弹窗前妥善保存，无法解密或丢失时需要重新重置。
- **前端构建**　Vite 插件将加密提交过程编译为本地字节码，每次构建随机分配指令编号、寄存器并调整独立指令的顺序。生产包不发布源码映射。虚拟机增加静态分析成本，无法阻止自动化浏览器运行原页面，也无法阻止控制浏览器的人在加密前读取输入。
- **服务端限流**　每个 IP 的登录策略、ALTCHA 挑战和加密挑战分别计数，各自上限为 60 次，每秒恢复 1 次。策略、验证和最终提交各申请一次加密挑战。登录额度上限为每 IP 30 次、每账号 8 次，分别每 2 秒和 15 秒恢复 1 次。用户名与邮箱共用账号额度，成功登录也计入。超限返回 HTTP 429。额度按进程维护，共用出口 IP 的用户会共享 IP 额度。

### Caddy 2.6.4

同机 Caddy 将请求转发到 `127.0.0.1:8090` 时，在对应的 `reverse_proxy` 中设置 `header_up X-Real-IP {remote_host}` 即可。服务仅信任来自回环地址的代理传入的有效 IP。已有此配置的站点无需升级或添加其他请求头。

## Nginx 反向代理配置示范

将以下配置放入 PhotolibIdp 域名（如 `auth.example.com`）的 Nginx 配置中。OAuth 授权回调与令牌兑换接口建议关闭访问日志或避免记录敏感查询参数。服务仅信任来自本机回环地址的代理传入的 `X-Real-IP`，同机 Nginx 需用客户端真实 IP 覆盖此头，以便为登录、挑战及注册等请求分别限流。

```nginx
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name auth.example.com;

    ssl_certificate     /etc/nginx/ssl/auth.example.com.pem;
    ssl_certificate_key /etc/nginx/ssl/auth.example.com.key;
    ssl_protocols       TLSv1.2 TLSv1.3;

    client_max_body_size 1m;

    location = /healthz {
        access_log off;
        proxy_pass http://127.0.0.1:8090;
    }

    location = /oauth/authorize {
        access_log off;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_pass http://127.0.0.1:8090;
    }

    location /api/v1/oauth/ {
        access_log off;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_pass http://127.0.0.1:8090;
    }

    # 「学号导入」上传 Excel 名单（服务端上限 10 MB），单独放宽请求体大小
    location = /api/v1/student-id-imports/parse {
        client_max_body_size 11m;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
        proxy_pass http://127.0.0.1:8090;
    }

    location / {
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 30s;
        proxy_pass http://127.0.0.1:8090;
    }
}
```

---

## 应用注册与对接流程（PhotoLib & Deplyt）

1. 使用管理员账号登录 PhotolibIdp，进入 **「应用注册与准入」**：
   - **注册 PhotoLib**：
     - 应用名称：`PhotoLib`
     - Client ID：`photolib`（或自动生成）
     - 回调 URL：`https://photolib.example.com/auth/callback`
     - 访问准入策略：选择「允许全部已启用的认证中心账号登录」（`ALL_AUTHENTICATED`）或按名单授权。
     - 下发的用户信息：勾选「学号」，并勾选「允许该应用为尚未登记学号的用户补录学号」（PhotoLib 的开放项目上传页需要读取学号，成员未登记时由其本人在 PhotoLib 填写后回写到认证中心）。
     - 复制生成的 `Client ID` 和 `Client Secret` 填入 PhotoLib 的 `.env`：
       ```properties
       IDP_PUBLIC_URL=https://auth.example.com
       IDP_CLIENT_ID=photolib
       IDP_CLIENT_SECRET=生成的密钥
       ```
   - **注册 Deplyt**：
     - 应用名称：`Deplyt`
     - Client ID：`deplyt`
     - 回调 URL：`https://deploy.example.com/auth/callback`
     - 访问准入策略：选择「仅允许管理员和下方勾选的账号登录」（`RESTRICTED`），勾选允许进入部署平台的成员。
     - 下发的用户信息：保持默认（邮箱、手机号、企业微信），**不要**勾选学号。
     - 复制生成的 `Client ID` 和 `Client Secret` 填入 Deplyt 的 `.env`：
       ```dotenv
       IDP_PUBLIC_URL=https://auth.example.com
       IDP_CLIENT_ID=deplyt
       IDP_CLIENT_SECRET='生成的密钥'
       ```
   - **注册 PhotolibMail**：
     - 应用名称：`PhotolibMail`
     - Client ID：`photolib-mail`
     - 回调 URL：`https://mail.example.com/auth/callback`
     - 访问准入策略：选择「仅允许管理员和下方勾选的账号登录」（`RESTRICTED`），点击「填入 PhotolibMail 推荐权限」（`mail.compose` / `mail.templates` / `mail.admin`），按成员勾选对应权限（例如为部长勾选 `mail.compose` 自定义消息发信，系统管理员默认自动拥有全部权限）。
     - 复制生成的 `Client ID` 和 `Client Secret` 填入 PhotolibMail 的 `.env`：
       ```dotenv
       IDP_PUBLIC_URL=https://auth.example.com
       IDP_CLIENT_ID=photolib-mail
       IDP_CLIENT_SECRET='生成的密钥'
       ```
2. **注册码与注册审核**：
   - 管理员在 PhotolibIdp 的 **「注册码」** 页新建注册码（可勾选审核通过后自动授予访问权的应用），把注册码与 PhotolibIdp 注册页链接（`https://auth.example.com/#register`）发给新成员。
   - 新成员填写注册码与邮箱后点击「发送验证码」，输入邮件中的 6 位验证码完成邮箱验证，才能提交注册申请（见下文「邮箱验证与找回密码」）。
   - 新成员提交申请后，管理员在 **「注册审核」** 页一键通过即可建号并授予应用访问权。

---

## 邮箱验证与找回密码（通过 PhotolibMail 发信）

PhotolibIdp 不直接连接 SMTP，而是调用 PhotolibMail 的统一发信接口（`POST /api/v1/send`，模板 `idp.register.verification` 与 `idp.password.reset`，可在 PhotolibMail「模板中心」调整样式）。接入步骤：

1. 在 PhotolibMail 控制台「接入应用」点击「快速添加 PhotolibIdp」（应用标识 `photolib-idp`，允许模板 `idp.*`），复制签发的 API Token。
2. 在 PhotolibIdp 的 `.env` 中填写 `IDP_MAIL_URL` 与 `IDP_MAIL_TOKEN` 后重启服务。

邮件均以同步模式发送并设置 `storeContent: false`，PhotolibMail 的发信流水只保留收件人、主题与状态，**验证码和重置链接不会被保存**，主题中也不包含验证码。

### 注册邮箱验证

- 发送验证码需要同时提供**有效的注册码**和**未被占用的邮箱**，避免接口被用来向任意邮箱发信。
- 验证码为 6 位数字，10 分钟内有效；同一邮箱 60 秒内只能发送一次、每小时最多 5 次；输错 5 次后验证码作废，需重新获取。
- 验证通过后获得 30 分钟有效的邮箱凭证，提交注册申请时必须携带且邮箱一致；凭证随申请提交一次性消耗。

### 忘记密码

- 登录页点击「忘记密码？」，输入登录账号或邮箱（不区分大小写），完成高难度 ALTCHA 后提交。无论账号是否存在，页面都返回相同提示，邮件在后台发送。
- 匹配到**已启用且登记了邮箱**的账号时，向该账号绑定的邮箱发送一次性重置链接（`https://auth.example.com/#reset-password?token=…`），30 分钟内有效；同一账号 60 秒内只发送一次，重新申请会使旧链接失效。
- 打开链接后需**输入两次新密码**（须一致，且至少 10 位并同时包含字母和数字），再完成一次高难度 ALTCHA。重置成功后链接作废，该账号的所有浏览器会话、设备信任和应用令牌失效，需用新密码重新登录。
- 链接在以下情况自动失效：密码已通过其他途径修改（包括管理员重置）、账号邮箱被修改、账号被停用或删除。
- 验证码、邮箱凭证与重置链接仅保存在内存中（与登录会话相同），服务重启后需重新获取。

### 管理员重置密码

管理员在「账号管理」中核对目标账号并完成高难度 ALTCHA，系统生成一次性临时密码交给管理员转交。该操作不发送邮件，并会使旧会话和未使用的邮箱重置链接失效。成员用临时密码登录后，须通过高难度 ALTCHA 并设置自己的密码。首次改密成功后，仅为当前浏览器签发新会话。

---

## 学号与按应用下发的用户信息

### 学号字段

- 每个账号可登记一个**学号**（可空、全局唯一，不区分大小写）。录入时会做全角转半角、去除空白并转为大写，规则与 PhotoLib 一致：2–64 位字母、数字、`_` 或 `-`。
- 管理员可在 **「账号管理」** 中查看、搜索、新建时填写或编辑学号；留空即清除。

### 按应用配置下发的用户信息（claims）

每个应用可单独勾选要下发的可选信息：`email`、`phone`、`wecomUserid`、`studentId`。账号 ID、用户名、显示姓名、管理员与启用标记始终下发。该配置作用于令牌兑换、刷新、`userinfo`、用户同步 `GET /api/v1/oauth/users` 以及单个用户查询 `GET /api/v1/oauth/users/{id}`。

- 新注册的应用默认下发邮箱、手机号、企业微信（即此前所有应用收到的内容），**学号需显式勾选**。
- 已勾选学号的应用即使账号未登记学号也会收到 `"studentId": ""`，便于区分「未登记」与「未授权」。
- 勾选「允许该应用为尚未登记学号的用户补录学号」后，应用可调用 `PUT /api/v1/oauth/users/{id}/student-id`（客户端凭证鉴权，请求体 `{"studentId": "..."}`）为**尚未登记学号**的账号写入学号；已登记的学号只能由认证中心管理员修改（重复提交同一学号视为成功，提交不同学号返回 409），学号被其他账号占用同样返回 409。

### Excel 批量导入学号

管理员在 **「学号导入」** 页上传 `.xlsx` 或 `.xls` 名单（不超过 10 MB、5000 行）：

1. 以第一行非空内容为表头，系统按常见表头（如「姓名」「学号」）建议姓名列与学号列，管理员可在下拉框中改选；多工作表时可切换工作表。数字格式的学号（如 `2023001.0`、`2.023001E6`）会还原为原始数字。
2. 按账号「显示姓名」匹配（忽略空格与间隔号），预览表标出 **待导入 / 无需变更 / 未匹配 / 同名待选 / 重复 / 学号冲突 / 无效**。管理员可直接修改学号、为未匹配或同名的行手动选择账号，然后「重新校验」。
3. 确认后只写入勾选的「待导入」行。提交按最终结果整体校验学号唯一性（允许两个账号互换学号），任何一行不合规则整批不写入。

### 状态文件结构版本

`idp-state.json` 带有 `schemaVersion` 字段。本地模式启动时升级旧文件并保存一次。迁移至 MySQL 时同一升级规则在内存中执行，原文件保持不变。

- **1 → 2**：引入学号与按应用下发信息。已注册应用保留原先的下发内容（邮箱、手机号、企业微信），其中 Client ID 为 `photolib` 的应用额外获得学号读取与补录权限；Deplyt 等其他应用的令牌响应保持不变。

若状态文件的版本高于当前程序支持的版本，程序会拒绝启动，以免旧版本覆盖新数据。
