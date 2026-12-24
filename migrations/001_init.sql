-- Пользователи. Email уникален без учёта регистра (utf8mb4_unicode_ci), в коде всё равно приводим к нижнему.
CREATE TABLE users (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  email VARCHAR(255) NOT NULL,
  name VARCHAR(100) NOT NULL DEFAULT '',
  role ENUM('student','admin') NOT NULL DEFAULT 'student',
  paddle_customer_id VARCHAR(64) NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_users_email (email)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Сессии: в cookie лежит случайный токен, в БД только его SHA-256.
CREATE TABLE sessions (
  token_hash BINARY(32) NOT NULL PRIMARY KEY,
  user_id BIGINT UNSIGNED NOT NULL,
  expires_at DATETIME NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  KEY idx_sessions_user (user_id),
  KEY idx_sessions_expires (expires_at),
  CONSTRAINT fk_sessions_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Одноразовые токены для входа по ссылке из письма.
CREATE TABLE login_tokens (
  token_hash BINARY(32) NOT NULL PRIMARY KEY,
  user_id BIGINT UNSIGNED NOT NULL,
  expires_at DATETIME NOT NULL,
  used_at DATETIME NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  KEY idx_login_tokens_expires (expires_at),
  CONSTRAINT fk_login_tokens_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Ключи доступа. Каждый курс и каждый бонус имеет свой ключ (course-<slug>, bonus-<slug>),
-- ключ создаётся вместе с курсом/бонусом.
CREATE TABLE entitlement_types (
  code VARCHAR(64) NOT NULL PRIMARY KEY,
  title VARCHAR(255) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Товары = цены в Paddle. placement: где показывать кнопку покупки.
CREATE TABLE products (
  paddle_price_id VARCHAR(64) NOT NULL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  amount_cents BIGINT NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'EUR',
  placement ENUM('landing','upsell','hidden') NOT NULL DEFAULT 'hidden',
  position INT NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Какие ключи открывает товар.
CREATE TABLE product_entitlements (
  paddle_price_id VARCHAR(64) NOT NULL,
  entitlement VARCHAR(64) NOT NULL,
  PRIMARY KEY (paddle_price_id, entitlement),
  CONSTRAINT fk_pe_product FOREIGN KEY (paddle_price_id) REFERENCES products(paddle_price_id) ON DELETE CASCADE,
  CONSTRAINT fk_pe_type FOREIGN KEY (entitlement) REFERENCES entitlement_types(code) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE purchases (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  paddle_transaction_id VARCHAR(64) NOT NULL,
  user_id BIGINT UNSIGNED NOT NULL,
  total_cents BIGINT NOT NULL,
  currency CHAR(3) NOT NULL,
  refunded_at DATETIME NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_purchases_txn (paddle_transaction_id),
  KEY idx_purchases_user (user_id),
  CONSTRAINT fk_purchases_user FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE purchase_items (
  purchase_id BIGINT UNSIGNED NOT NULL,
  paddle_price_id VARCHAR(64) NOT NULL,
  amount_cents BIGINT NOT NULL,
  PRIMARY KEY (purchase_id, paddle_price_id),
  CONSTRAINT fk_pi_purchase FOREIGN KEY (purchase_id) REFERENCES purchases(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Права доступа. Одна строка на (пользователь, ключ); повторная выдача обновляет срок/статус.
-- purchase_id нужен, чтобы при возврате закрыть именно то, что дал этот платёж.
CREATE TABLE entitlements (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  user_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(64) NOT NULL,
  status ENUM('active','revoked') NOT NULL DEFAULT 'active',
  source ENUM('purchase','manual') NOT NULL,
  purchase_id BIGINT UNSIGNED NULL,
  starts_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at DATETIME NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY uq_entitlements_user_code (user_id, code),
  KEY idx_entitlements_code (code),
  CONSTRAINT fk_ent_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_ent_type FOREIGN KEY (code) REFERENCES entitlement_types(code),
  CONSTRAINT fk_ent_purchase FOREIGN KEY (purchase_id) REFERENCES purchases(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Курсы. draft — видит только админ; published — видят владельцы ключа;
-- archived — новым покупателям ключ не выдаётся, у прежних доступ остаётся.
CREATE TABLE courses (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  slug VARCHAR(128) NOT NULL,
  title VARCHAR(255) NOT NULL,
  description TEXT NOT NULL,
  icon VARCHAR(16) NOT NULL DEFAULT '✏️',
  entitlement VARCHAR(64) NOT NULL,
  status ENUM('draft','published','archived') NOT NULL DEFAULT 'draft',
  position INT NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_courses_slug (slug),
  UNIQUE KEY uq_courses_entitlement (entitlement),
  CONSTRAINT fk_courses_type FOREIGN KEY (entitlement) REFERENCES entitlement_types(code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- video_provider + video_id вместо ссылки: позже можно перенести видео на другой хостинг.
-- id урока постоянный: прогресс и ссылки не ломаются при смене порядка.
CREATE TABLE lessons (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  course_id BIGINT UNSIGNED NOT NULL,
  title VARCHAR(255) NOT NULL,
  body TEXT NOT NULL,
  video_provider ENUM('youtube') NOT NULL DEFAULT 'youtube',
  video_id VARCHAR(64) NOT NULL DEFAULT '',
  duration VARCHAR(16) NOT NULL DEFAULT '',
  position INT NOT NULL DEFAULT 0,
  published TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  KEY idx_lessons_course (course_id, position),
  CONSTRAINT fk_lessons_course FOREIGN KEY (course_id) REFERENCES courses(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE lesson_progress (
  user_id BIGINT UNSIGNED NOT NULL,
  lesson_id BIGINT UNSIGNED NOT NULL,
  completed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (user_id, lesson_id),
  CONSTRAINT fk_progress_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_progress_lesson FOREIGN KEY (lesson_id) REFERENCES lessons(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Материалы урока (PDF, JPEG). path относительно FILES_DIR.
CREATE TABLE lesson_files (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  lesson_id BIGINT UNSIGNED NOT NULL,
  title VARCHAR(255) NOT NULL,
  path VARCHAR(512) NOT NULL,
  size_bytes BIGINT NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  KEY idx_lesson_files_lesson (lesson_id),
  CONSTRAINT fk_lesson_files_lesson FOREIGN KEY (lesson_id) REFERENCES lessons(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Бонусы: видео (YouTube) или файл. У файла есть номер версии.
CREATE TABLE bonuses (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  slug VARCHAR(128) NOT NULL,
  title VARCHAR(255) NOT NULL,
  kind ENUM('video','file') NOT NULL,
  entitlement VARCHAR(64) NOT NULL,
  video_provider ENUM('youtube') NOT NULL DEFAULT 'youtube',
  video_id VARCHAR(64) NOT NULL DEFAULT '',
  file_path VARCHAR(512) NOT NULL DEFAULT '',
  file_name VARCHAR(255) NOT NULL DEFAULT '',
  version INT NOT NULL DEFAULT 0,
  status ENUM('published','archived') NOT NULL DEFAULT 'published',
  position INT NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_bonuses_slug (slug),
  UNIQUE KEY uq_bonuses_entitlement (entitlement),
  CONSTRAINT fk_bonuses_type FOREIGN KEY (entitlement) REFERENCES entitlement_types(code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Журнал webhook-событий Paddle: идемпотентность и повторная обработка из админки.
CREATE TABLE paddle_events (
  event_id VARCHAR(64) NOT NULL PRIMARY KEY,
  event_type VARCHAR(128) NOT NULL,
  payload LONGTEXT NOT NULL,
  received_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  processed_at DATETIME NULL,
  error TEXT NULL,
  KEY idx_paddle_events_processed (processed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
