CREATE TABLE IF NOT EXISTS idp_state (
    id TINYINT PRIMARY KEY,
    schema_version INT NOT NULL,
    revision BIGINT NOT NULL,
    next_user_id BIGINT NOT NULL,
    next_app_id BIGINT NOT NULL,
    next_code_id BIGINT NOT NULL,
    next_application_id BIGINT NOT NULL,
    slogan TEXT NOT NULL,
    updated_at DATETIME(6),
    fingerprint_key VARBINARY(43) NOT NULL,
    CHECK (id = 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idp_users (
    id BIGINT PRIMARY KEY,
    username TEXT NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    display_name TEXT NOT NULL,
    email TEXT NOT NULL,
    phone TEXT NOT NULL,
    wecom_userid TEXT NOT NULL,
    student_id VARCHAR(64) NOT NULL,
    admin BOOLEAN NOT NULL,
    enabled BOOLEAN NOT NULL,
    must_change_password BOOLEAN NOT NULL,
    version INT NOT NULL,
    created_at DATETIME(6),
    updated_at DATETIME(6),
    deleted BOOLEAN NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idp_apps (
    id BIGINT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL,
    client_id TEXT NOT NULL,
    secret_hash VARCHAR(255) NOT NULL,
    redirect_uris JSON NOT NULL,
    homepage_url TEXT NOT NULL,
    webhook_url TEXT NOT NULL,
    access_policy VARCHAR(32) NOT NULL,
    allowed_user_ids JSON NOT NULL,
    claims JSON NOT NULL,
    student_id_fill BOOLEAN NOT NULL,
    permissions JSON NOT NULL,
    default_permissions JSON NOT NULL,
    user_permissions JSON NOT NULL,
    enabled BOOLEAN NOT NULL,
    version INT NOT NULL,
    created_at DATETIME(6),
    updated_at DATETIME(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idp_registration_codes (
    id BIGINT PRIMARY KEY,
    code VARCHAR(64) NOT NULL,
    name TEXT NOT NULL,
    allowed_app_ids JSON NOT NULL,
    max_uses INT NOT NULL,
    used_count INT NOT NULL,
    valid_from DATETIME(6),
    valid_until DATETIME(6),
    enabled BOOLEAN NOT NULL,
    version INT NOT NULL,
    created_by BIGINT NOT NULL,
    created_at DATETIME(6),
    updated_at DATETIME(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idp_registration_applications (
    id BIGINT PRIMARY KEY,
    code_id BIGINT NOT NULL,
    username VARCHAR(64) NOT NULL,
    display_name TEXT NOT NULL,
    email TEXT NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    status VARCHAR(16) NOT NULL,
    pending_username VARCHAR(64) NOT NULL,
    pending_email TEXT NOT NULL,
    reviewer_id BIGINT NOT NULL,
    reviewed_at DATETIME(6),
    reject_reason TEXT NOT NULL,
    user_id BIGINT NOT NULL,
    created_at DATETIME(6),
    updated_at DATETIME(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idp_login_logs (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    occurred_at DATETIME(6) NOT NULL,
    user_id BIGINT NOT NULL,
    username TEXT COLLATE utf8mb4_bin NOT NULL,
    ip VARCHAR(45) CHARACTER SET ascii NOT NULL,
    location TEXT NOT NULL,
    browser_fingerprint VARCHAR(43) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    verification VARCHAR(16) NOT NULL,
    altcha_cost INT UNSIGNED NOT NULL,
    result VARCHAR(32) NOT NULL,
    INDEX login_by_time (occurred_at),
    INDEX login_by_account (username(64), id),
    INDEX login_by_result (result, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
