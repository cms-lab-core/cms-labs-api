-- +migrate Up
-- Take a full Core backup BEFORE deploying. Application credentials and
-- tokens for interactive users stay in Core. Only service attempts retire.
DELETE FROM `{{.DB_TABLE_PREFIX}}token_attempts` WHERE `target_id` IS NOT NULL;
ALTER TABLE `{{.DB_TABLE_PREFIX}}token_attempts`
  DROP FOREIGN KEY `fk_token_attempts_target`, DROP COLUMN `target_id`;
DROP TABLE IF EXISTS `{{.DB_TABLE_PREFIX}}target_users`;
DROP TABLE IF EXISTS `{{.DB_TABLE_PREFIX}}target_relations`;
DROP TABLE IF EXISTS `{{.DB_TABLE_PREFIX}}target_addons`;
DROP TABLE IF EXISTS `{{.DB_TABLE_PREFIX}}targets`;
DROP TABLE IF EXISTS `{{.DB_TABLE_PREFIX}}service_cards`;

-- +migrate Down
-- Structure only. Restore data from the pre-deployment backup.
CREATE TABLE `{{.DB_TABLE_PREFIX}}service_cards`
(
  `id`          bigint unsigned AUTO_INCREMENT,
  `created_at`  datetime(3),
  `updated_at`  datetime(3),
  `image_url`   varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci,
  `url`         varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci,
  `name`        varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci,
  `description` varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci,
  `order`       bigint,
  `is_active`   boolean,
  PRIMARY KEY (`id`)
);

CREATE TABLE `{{.DB_TABLE_PREFIX}}targets`
(
  `id`              varchar(255) NOT NULL,
  `type`            varchar(50)  NOT NULL,
  `name`            varchar(255) NOT NULL,
  `description`     text,
  `links`           json,
  `internal_links`  json,
  `tags`            json,
  `internal_tags`   json,
  `synchronized_at` datetime(3),
  `created_at`      datetime(3),
  `updated_at`      datetime(3),
  PRIMARY KEY (`id`),
  INDEX             `idx_targets_type` (`type`),
  UNIQUE INDEX `idx_targets_name` (`name`)
);

CREATE TABLE `{{.DB_TABLE_PREFIX}}target_addons`
(
  `id`         bigint unsigned AUTO_INCREMENT,
  `created_at` datetime(3),
  `updated_at` datetime(3),
  `target_id`  varchar(255) NOT NULL,
  `addon_type` varchar(50)  NOT NULL,
  `addon_id`   varchar(36)  NOT NULL,
  `config`     json         NOT NULL,
  PRIMARY KEY (`id`),
  INDEX        `idx_target_addons_target_id` (`target_id`),
  CONSTRAINT `fk_target_addons_target` FOREIGN KEY (`target_id`) REFERENCES `{{.DB_TABLE_PREFIX}}targets` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
);

CREATE TABLE `{{.DB_TABLE_PREFIX}}target_relations`
(
  `id`             bigint unsigned AUTO_INCREMENT,
  `from_target_id` varchar(255) NOT NULL,
  `to_target_id`   varchar(255) NOT NULL,
  `relation_type`  varchar(255) NOT NULL,
  `created_at`     datetime(3),
  `updated_at`     datetime(3),
  PRIMARY KEY (`id`),
  INDEX            `idx_target_relations_from_target_id` (`from_target_id`),
  INDEX            `idx_target_relations_to_target_id` (`to_target_id`),
  CONSTRAINT `fk_target_relations_from` FOREIGN KEY (`from_target_id`) REFERENCES `{{.DB_TABLE_PREFIX}}targets` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `fk_target_relations_to` FOREIGN KEY (`to_target_id`) REFERENCES `{{.DB_TABLE_PREFIX}}targets` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `uniq_target_relations` UNIQUE (`from_target_id`, `to_target_id`, `relation_type`)
);

CREATE TABLE `{{.DB_TABLE_PREFIX}}target_users`
(
  `id`         bigint unsigned AUTO_INCREMENT,
  `created_at` datetime(3),
  `updated_at` datetime(3),
  `target_id`  varchar(255) NOT NULL,
  `user_id`    bigint unsigned,
  `roles`      json         NOT NULL,
  PRIMARY KEY (`id`),
  INDEX        `idx_target_users_target_id` (`target_id`),
  INDEX        `idx_target_users_user_id` (`user_id`),
  CONSTRAINT `fk_target_users_target` FOREIGN KEY (`target_id`) REFERENCES `{{.DB_TABLE_PREFIX}}targets` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `fk_target_users_user` FOREIGN KEY (`user_id`) REFERENCES `{{.DB_TABLE_PREFIX}}users` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
);

ALTER TABLE `{{.DB_TABLE_PREFIX}}token_attempts`
  ADD COLUMN `target_id` varchar(255) NULL AFTER `server_id`;

ALTER TABLE `{{.DB_TABLE_PREFIX}}token_attempts`
  ADD CONSTRAINT `fk_token_attempts_target` FOREIGN KEY (`target_id`) REFERENCES `{{.DB_TABLE_PREFIX}}targets` (`id`) ON DELETE CASCADE ON UPDATE CASCADE;
