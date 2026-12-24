-- Демо-данные из прототипа: курс из 6 уроков, 3 бонуса и один товар, который открывает всё.
-- Обычно контент заводится в админке (/admin); этот файл — для быстрого старта и тестов.
-- Замените pri_REPLACE_course на реальный Price ID из Paddle и выполните:
--   docker compose exec -T db mariadb -uschool -pschool school < scripts/seed.sql

INSERT INTO entitlement_types (code, title) VALUES
  ('course-sketching-from-zero', 'Sketching from Zero'),
  ('bonus-abstract-drawing',     'Abstract Drawing'),
  ('bonus-materials-buying-guide', 'Materials Buying Guide'),
  ('bonus-printable-sketchbook', 'Printable Sketchbook');

INSERT INTO courses (slug, title, description, icon, entitlement, status, position) VALUES
  ('sketching-from-zero', 'Sketching from Zero', 'From basic shapes to a full scene in six lessons.', '✏️', 'course-sketching-from-zero', 'published', 1);

INSERT INTO lessons (course_id, title, body, video_id, duration, position, published)
SELECT c.id, l.title, '', 'dQw4w9WgXcQ', l.duration, l.pos, 1
FROM courses c JOIN (
  SELECT 'Basic Shapes' AS title, '8:10' AS duration, 1 AS pos UNION ALL
  SELECT 'Apple and Lemon', '8:24', 2 UNION ALL
  SELECT 'Cup and Donut', '9:12', 3 UNION ALL
  SELECT 'Vase with Flowers', '9:08', 4 UNION ALL
  SELECT 'Architecture', '9:36', 5 UNION ALL
  SELECT 'Figure and Scene', '9:50', 6
) l WHERE c.slug = 'sketching-from-zero';

-- Файловые бонусы без файла ученикам не видны: загрузите PDF в админке (Бонусы).
INSERT INTO bonuses (slug, title, kind, entitlement, video_id, position) VALUES
  ('abstract-drawing', 'Abstract Drawing', 'video', 'bonus-abstract-drawing', 'dQw4w9WgXcQ', 1),
  ('materials-buying-guide', 'Materials Buying Guide', 'file', 'bonus-materials-buying-guide', '', 2),
  ('printable-sketchbook', 'Printable Sketchbook', 'file', 'bonus-printable-sketchbook', '', 3);

-- Один товар открывает курс и все бонусы (как в прототипе).
INSERT INTO products (paddle_price_id, name, amount_cents, currency, placement, position) VALUES
  ('pri_REPLACE_course', 'Sketching from Zero + all bonuses', 1499, 'EUR', 'landing', 1);

INSERT INTO product_entitlements (paddle_price_id, entitlement) VALUES
  ('pri_REPLACE_course', 'course-sketching-from-zero'),
  ('pri_REPLACE_course', 'bonus-abstract-drawing'),
  ('pri_REPLACE_course', 'bonus-materials-buying-guide'),
  ('pri_REPLACE_course', 'bonus-printable-sketchbook');
