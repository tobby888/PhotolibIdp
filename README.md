# PhotolibIdp

PhotolibIdp 是 PhotoLib 与 Deplyt 等配套服务的统一身份认证与访问准入中心（IdP）。

- **职责边界**：PhotolibIdp 负责集中管理成员账号生命周期（创建、启停、重置密码、删除）、注册码发放与注册申请审核、应用注册（生成 `clientId` 与 `clientSecret`、配置回调 URL）、以及**账号是否有权访问某应用服务**的准入控制；各应用内部的业务细粒度权限（如 PhotoLib 的权限组、校区与图库可见范围）由各应用自行管理。
- **外观策略**：PhotolibIdp 不设图标（Icon），仅展示由管理员在控制台设置的标语（Slogan）。
- **单二进制打包**：后端采用 Go 编写，前端采用 Svelte 5 + Vite 编写，构建时将 `webui/dist` 静态资源直接嵌入 Go 二进制可执行文件中。

---

## 构建与本地验证

需 Go 1.26 与 Node 22+：

```sh
npm --prefix frontend ci
npm --prefix frontend test
npm --prefix frontend run build
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o photolib-idp .
```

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
| `IDP_LISTEN_ADDR` | 本地监听地址，默认 `127.0.0.1:8090`，供同机 Nginx HTTPS 反向代理转发。 |
| `IDP_PUBLIC_URL` | PhotolibIdp 的对外 HTTPS 源地址，例如 `https://auth.example.com`。 |
| `IDP_STATE_DIR` | 状态存储目录（保存账号、应用注册、注册码、审核记录与标语设置）。systemd 默认使用 `/var/lib/photolib-idp`。 |
| `IDP_ADMIN_USERNAME` | 首次启动且尚无管理员时创建的初始管理员账号，默认 `admin`。 |
| `IDP_ADMIN_DISPLAY_NAME` | 初始管理员显示姓名，默认 `系统管理员`。 |
| `IDP_ADMIN_PASSWORD` | 初始管理员密码，首次启动自动创建管理员后可清空。 |
| `IDP_ADMIN_EMAIL` | 可选，初始管理员邮箱。 |
| `IDP_MAIL_URL` | PhotolibMail 地址，同机部署填 `http://127.0.0.1:8092`（明文 HTTP 仅允许回环地址，其他地址须为 HTTPS）。用于发送注册邮箱验证码与找回密码链接。 |
| `IDP_MAIL_TOKEN` | 在 PhotolibMail「接入应用」为 PhotolibIdp 签发的 API Token（应用标识 `photolib-idp`，允许模板 `idp.*`）。与 `IDP_MAIL_URL` 同时留空则不接入邮件，此时无法注册、也无法通过邮箱找回密码。 |

---

## 密码请求保护与升级

登录、首次修改初始密码、个人改密、注册申请和邮件重置密码确认这五个接口只接受加密请求。升级时先构建前端，再将其嵌入 Go 二进制一起发布，并刷新已打开的登录页。明文提交会收到 `400 INVALID_PASSWORD_REQUEST`，缺少 ALTCHA 凭证的旧版加密登录请求会收到 `400 INVALID_ALTCHA`。现有 bcrypt 密码哈希和应用 OAuth 接口保持兼容。

### 登录前的 ALTCHA 验证

每次使用账号或邮箱登录时，先勾选「我不是机器人」，验证完成后才能点击「登录」。从应用跳转到统一认证中心登录或切换账号时也需要验证。已有会话直接授权、注册、改密和找回密码的流程保持不变。

1. 勾选时，浏览器向同源的 `POST /api/v1/auth/altcha-challenge` 申请有效期为 2 分钟的签名挑战。成功响应为 ALTCHA v2 挑战对象。组件和 Web Worker 随前端一起发布，浏览器在本地完成工作量证明，无需配置第三方服务或额外密钥。
2. 点击登录后，客户端将组件生成的 `altcha` 与 `username`、`password` 一起加密，提交到 `POST /api/v1/auth/login`。服务端在核对账号密码之前验证签名、有效期和工作量证明。无效、过期或重复使用的凭证均返回 `400 INVALID_ALTCHA`。
3. 挑战与浏览器和申请时的会话绑定，每次登录尝试只能使用一次。密码错误后需要重新勾选。签名密钥由服务端为每次挑战随机生成，仅保存在当前进程内存中。两类挑战的签发和登录请求都需到达同一实例。

### 密码提交

- **浏览器要求**　通过与 `IDP_PUBLIC_URL` 一致的 HTTPS 地址访问，启用 Cookie 和 Web Crypto。加密失败时页面停止提交。服务返回一年期 HSTS，CSP 禁止浏览器原生表单提交。请确保代理不缓存挑战、页面或认证响应，日志不记录请求体、Cookie 和令牌。
- **一次性挑战**　每次提交前，浏览器向 `POST /api/v1/auth/password-challenge` 申请临时公钥和随机挑战。挑战有效期 60 秒，与 HttpOnly 浏览器 Cookie 及申请时的会话绑定。私钥仅驻留在服务进程内存中，匹配的挑战在解密前即被消耗，服务重启后失效。挑战和提交请求必须到达同一实例。
- **混合加密**　浏览器将表单按 1 KiB 分块填充，使用 RFC 9180 HPKE（P-384、HKDF-SHA384、AES-256-GCM）加密，绑定站点源、HTTP 方法、路径和挑战编号。请求体仅含 `challengeId` 与 `ciphertext`。HTTPS 仍负责认证站点、保护脚本和公钥的来源，以及保护 Cookie 和响应。
- **前端构建**　Vite 插件将五种提交过程编译为本地字节码，每次构建随机分配指令编号、寄存器并调整独立指令的顺序。生产包不发布源码映射。虚拟机增加静态分析成本，无法阻止自动化浏览器运行原页面，也无法阻止控制浏览器的人在加密前读取输入。
- **服务端限流**　每个 IP 的 ALTCHA 挑战和加密挑战分别计数，各自上限为 60 次，每秒恢复 1 次。登录额度上限为每 IP 30 次、每账号 8 次，分别每 2 秒和 15 秒恢复 1 次。用户名与邮箱共用账号额度，成功登录也计入。超限返回 HTTP 429。额度按进程维护，共用出口 IP 的用户会共享 IP 额度。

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

- 登录页点击「忘记密码？」，输入登录账号或邮箱（不区分大小写）。无论账号是否存在，页面都返回相同提示，邮件在后台发送，不会泄露账号是否存在。
- 匹配到**已启用且登记了邮箱**的账号时，向该账号绑定的邮箱发送一次性重置链接（`https://auth.example.com/#reset-password?token=…`），30 分钟内有效；同一账号 60 秒内只发送一次，重新申请会使旧链接失效。
- 打开链接后需**输入两次新密码**（须一致，且至少 10 位并同时包含字母和数字）。重置成功后链接作废，该账号在所有浏览器会话与各应用的访问令牌全部失效，需用新密码重新登录。
- 链接在以下情况自动失效：密码已通过其他途径修改（包括管理员重置）、账号邮箱被修改、账号被停用或删除。
- 验证码、邮箱凭证与重置链接仅保存在内存中（与登录会话相同），服务重启后需重新获取。

### 管理员重置密码（保持不变）

管理员在「账号管理」中为成员重置密码的通道保持原样：系统生成一次性临时密码交给管理员转交，成员用临时密码登录后必须先修改为自己的密码，管理员无从得知成员的最终密码。该操作不发送邮件，并会立即使成员尚未使用的邮箱重置链接失效。未登记邮箱或邮件服务未接入时，成员只能通过此通道找回密码。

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

`idp-state.json` 带有 `schemaVersion` 字段。新版本程序启动时会自动把旧文件升级并保存一次（升级前请照常备份状态目录）：

- **1 → 2**：引入学号与按应用下发信息。已注册应用保留原先的下发内容（邮箱、手机号、企业微信），其中 Client ID 为 `photolib` 的应用额外获得学号读取与补录权限；Deplyt 等其他应用的令牌响应保持不变。

若状态文件的版本高于当前程序支持的版本，程序会拒绝启动，以免旧版本覆盖新数据。
