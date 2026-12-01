CREATE TABLE user_permission_overrides (
    user_id BIGINT NOT NULL,
    auth_key VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    effect VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    updated_by BIGINT NOT NULL,
    update_time DATETIME(6) NOT NULL,
    PRIMARY KEY (user_id,auth_key),
    CONSTRAINT ck_user_permission_effect CHECK (effect = 'deny')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
