-- Run once before enabling web_projects.library_mode. Existing projects stay unfiled.
ALTER TABLE web_project
  ADD COLUMN folder_id BIGINT NOT NULL DEFAULT 0,
  ADD KEY idx_wp_time (owner_user_id, update_time, id),
  ADD KEY idx_wp_folder_time (owner_user_id, folder_id, update_time, id),
  ADD KEY idx_wp_state_time (owner_user_id, status, update_time, id);

CREATE TABLE web_project_folder (
  owner_user_id BIGINT NOT NULL,
  id            BIGINT NOT NULL,
  parent_id     BIGINT NOT NULL DEFAULT 0,
  name          VARCHAR(64) NOT NULL,
  name_key      VARBINARY(256) NOT NULL,
  revision      BIGINT NOT NULL DEFAULT 1,
  create_time   DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  update_time   DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
                ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (owner_user_id, id),
  UNIQUE KEY uk_wpf_sibling (owner_user_id, parent_id, name_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE web_project_gram (
  owner_user_id BIGINT NOT NULL,
  project_id    BIGINT NOT NULL,
  gram          VARBINARY(8) NOT NULL,
  PRIMARY KEY (owner_user_id, project_id, gram),
  KEY idx_wpg_term (owner_user_id, gram, project_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
