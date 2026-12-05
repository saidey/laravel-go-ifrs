CREATE TABLE `ifrs_entities` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `currency_id` BIGINT UNSIGNED,
  `parent_id` BIGINT UNSIGNED,
  `name` VARCHAR(300) NOT NULL,
  `multi_currency` TINYINT(1) NOT NULL DEFAULT 0,
  `mid_year_balances` TINYINT(1) NOT NULL DEFAULT 0,
  `year_start` INTEGER NOT NULL DEFAULT 1,
  `destroyed_at` DATETIME,
  `locale` VARCHAR(20) NOT NULL DEFAULT 'en_GB',
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`parent_id`) REFERENCES `ifrs_entities` (`id`)
);

CREATE TABLE `ifrs_currencies` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `name` VARCHAR(300) NOT NULL,
  `currency_code` VARCHAR(3) NOT NULL,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`)
);

CREATE TABLE `ifrs_exchange_rates` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `valid_from` DATETIME NOT NULL,
  `valid_to` DATETIME,
  `rate` DECIMAL(13,4) NOT NULL DEFAULT 1,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`)
);

CREATE TABLE `ifrs_reporting_periods` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `period_count` INTEGER NOT NULL,
  `calendar_year` YEAR NOT NULL,
  `destroyed_at` DATETIME,
  `status` ENUM('OPEN', 'CLOSED', 'ADJUSTING') NOT NULL DEFAULT 'OPEN',
  `closing_date` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`)
);

CREATE TABLE `ifrs_recycled_objects` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `user_id` BIGINT UNSIGNED NOT NULL,
  `recyclable_id` BIGINT NOT NULL,
  `recyclable_type` VARCHAR(300) NOT NULL,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`user_id`) REFERENCES `users` (`id`)
);

CREATE TABLE `ifrs_categories` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `name` VARCHAR(300) NOT NULL,
  `destroyed_at` DATETIME,
  `category_type` ENUM('NON_CURRENT_ASSET', 'CONTRA_ASSET', 'INVENTORY', 'BANK', 'CURRENT_ASSET', 'RECEIVABLE', 'NON_CURRENT_LIABILITY', 'CONTROL', 'CURRENT_LIABILITY', 'PAYABLE', 'RECONCILIATION', 'EQUITY', 'OPERATING_REVENUE', 'OPERATING_EXPENSE', 'NON_OPERATING_REVENUE', 'DIRECT_EXPENSE', 'OVERHEAD_EXPENSE', 'OTHER_EXPENSE') NOT NULL,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`)
);

CREATE TABLE `ifrs_accounts` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `category_id` BIGINT UNSIGNED,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `code` INTEGER NOT NULL,
  `name` VARCHAR(255) NOT NULL,
  `description` VARCHAR(1000),
  `destroyed_at` DATETIME,
  `account_type` ENUM('NON_CURRENT_ASSET', 'CONTRA_ASSET', 'INVENTORY', 'BANK', 'CURRENT_ASSET', 'RECEIVABLE', 'NON_CURRENT_LIABILITY', 'CONTROL', 'CURRENT_LIABILITY', 'PAYABLE', 'RECONCILIATION', 'EQUITY', 'OPERATING_REVENUE', 'OPERATING_EXPENSE', 'NON_OPERATING_REVENUE', 'DIRECT_EXPENSE', 'OVERHEAD_EXPENSE', 'OTHER_EXPENSE') NOT NULL,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`category_id`) REFERENCES `ifrs_categories` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`)
);

CREATE TABLE `ifrs_vats` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `account_id` BIGINT UNSIGNED,
  `code` VARCHAR(1) NOT NULL,
  `name` VARCHAR(300) NOT NULL,
  `rate` DECIMAL(13,4) NOT NULL,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`account_id`) REFERENCES `ifrs_accounts` (`id`)
);

CREATE TABLE `ifrs_balances` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `account_id` BIGINT UNSIGNED NOT NULL,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `exchange_rate_id` BIGINT UNSIGNED NOT NULL,
  `reporting_period_id` BIGINT UNSIGNED NOT NULL,
  `reference` VARCHAR(255),
  `transaction_date` DATETIME NOT NULL,
  `transaction_no` VARCHAR(255) NOT NULL,
  `balance` DECIMAL(13,4) NOT NULL,
  `destroyed_at` DATETIME,
  `transaction_type` ENUM('IN', 'BL', 'JN') NOT NULL DEFAULT 'JN',
  `balance_type` ENUM('D', 'C') NOT NULL DEFAULT 'D',
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`),
  FOREIGN KEY (`exchange_rate_id`) REFERENCES `ifrs_exchange_rates` (`id`),
  FOREIGN KEY (`account_id`) REFERENCES `ifrs_accounts` (`id`),
  FOREIGN KEY (`reporting_period_id`) REFERENCES `ifrs_reporting_periods` (`id`)
);

CREATE TABLE `ifrs_transactions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `account_id` BIGINT UNSIGNED NOT NULL,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `exchange_rate_id` BIGINT UNSIGNED NOT NULL,
  `transaction_date` DATETIME NOT NULL,
  `reference` VARCHAR(255),
  `transaction_no` VARCHAR(255) NOT NULL,
  `narration` VARCHAR(1000) NOT NULL,
  `credited` TINYINT(1) NOT NULL DEFAULT 1,
  `destroyed_at` DATETIME,
  `transaction_type` ENUM('CS', 'IN', 'CN', 'RC', 'CP', 'BL', 'DN', 'PY', 'CE', 'JN') NOT NULL,
  `main_account_amount` DECIMAL(13,4) NOT NULL DEFAULT 0,
  `compound` TINYINT(1) NOT NULL DEFAULT 0,
  `attachment_id` BIGINT UNSIGNED,
  `attachment_type` VARCHAR(255),
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`),
  FOREIGN KEY (`exchange_rate_id`) REFERENCES `ifrs_exchange_rates` (`id`),
  FOREIGN KEY (`account_id`) REFERENCES `ifrs_accounts` (`id`)
);

CREATE TABLE `ifrs_assignments` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `transaction_id` BIGINT UNSIGNED NOT NULL,
  `forex_account_id` BIGINT UNSIGNED,
  `assignment_date` DATETIME NOT NULL,
  `cleared_id` BIGINT UNSIGNED NOT NULL,
  `cleared_type` VARCHAR(300) NOT NULL,
  `amount` DECIMAL(13,4) NOT NULL,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`transaction_id`) REFERENCES `ifrs_transactions` (`id`),
  FOREIGN KEY (`forex_account_id`) REFERENCES `ifrs_accounts` (`id`)
);

CREATE TABLE `ifrs_line_items` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `account_id` BIGINT UNSIGNED NOT NULL,
  `transaction_id` BIGINT UNSIGNED,
  `narration` VARCHAR(500),
  `amount` DECIMAL(13,4) NOT NULL,
  `quantity` DECIMAL(13,4) NOT NULL DEFAULT 1,
  `vat_inclusive` TINYINT(1) NOT NULL DEFAULT 0,
  `destroyed_at` DATETIME,
  `credited` TINYINT(1) NOT NULL DEFAULT 0,
  `compound_vat` TINYINT(1) NOT NULL DEFAULT 0,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`account_id`) REFERENCES `ifrs_accounts` (`id`),
  FOREIGN KEY (`transaction_id`) REFERENCES `ifrs_transactions` (`id`)
);

CREATE TABLE `ifrs_ledgers` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `transaction_id` BIGINT UNSIGNED NOT NULL,
  `vat_id` BIGINT UNSIGNED,
  `post_account` BIGINT UNSIGNED NOT NULL,
  `folio_account` BIGINT UNSIGNED NOT NULL,
  `line_item_id` BIGINT UNSIGNED,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `posting_date` DATETIME NOT NULL,
  `amount` DECIMAL(13,4) NOT NULL,
  `hash` VARCHAR(500),
  `destroyed_at` DATETIME,
  `entry_type` ENUM('D', 'C') NOT NULL,
  `rate` DECIMAL(13,4) NOT NULL DEFAULT 1,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`),
  FOREIGN KEY (`vat_id`) REFERENCES `ifrs_vats` (`id`),
  FOREIGN KEY (`transaction_id`) REFERENCES `ifrs_transactions` (`id`),
  FOREIGN KEY (`post_account`) REFERENCES `ifrs_accounts` (`id`),
  FOREIGN KEY (`folio_account`) REFERENCES `ifrs_accounts` (`id`),
  FOREIGN KEY (`line_item_id`) REFERENCES `ifrs_line_items` (`id`)
);

CREATE TABLE `ifrs_closing_rates` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `reporting_period_id` BIGINT UNSIGNED NOT NULL,
  `exchange_rate_id` BIGINT UNSIGNED NOT NULL,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`reporting_period_id`) REFERENCES `ifrs_reporting_periods` (`id`),
  FOREIGN KEY (`exchange_rate_id`) REFERENCES `ifrs_exchange_rates` (`id`)
);

CREATE TABLE `ifrs_closing_transactions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `entity_id` BIGINT UNSIGNED NOT NULL,
  `reporting_period_id` BIGINT UNSIGNED NOT NULL,
  `transaction_id` BIGINT UNSIGNED NOT NULL,
  `currency_id` BIGINT UNSIGNED NOT NULL,
  `destroyed_at` DATETIME,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`entity_id`) REFERENCES `ifrs_entities` (`id`),
  FOREIGN KEY (`reporting_period_id`) REFERENCES `ifrs_reporting_periods` (`id`),
  FOREIGN KEY (`transaction_id`) REFERENCES `ifrs_transactions` (`id`),
  FOREIGN KEY (`currency_id`) REFERENCES `ifrs_currencies` (`id`)
);

CREATE TABLE `ifrs_applied_vats` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `vat_id` BIGINT UNSIGNED NOT NULL,
  `line_item_id` BIGINT UNSIGNED NOT NULL,
  `amount` DECIMAL(13,4) NOT NULL,
  `deleted_at` TIMESTAMP,
  `created_at` TIMESTAMP,
  `updated_at` TIMESTAMP,
  FOREIGN KEY (`vat_id`) REFERENCES `ifrs_vats` (`id`),
  FOREIGN KEY (`line_item_id`) REFERENCES `ifrs_line_items` (`id`)
);
