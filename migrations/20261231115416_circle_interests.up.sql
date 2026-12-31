SET lock_timeout = '5s';

-- #439 旧应用可按原字段读写，不重算存量圈子。
ALTER TABLE domains.circle
    ADD COLUMN category_source text NOT NULL DEFAULT '',
    ADD COLUMN interest_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN secondary_category_ids jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN interest_tags jsonb NOT NULL DEFAULT '[]';

COMMENT ON COLUMN domains.circle.category_source IS '空为未处理或历史记录，manual 人工，cleared 人工清除，auto 自动';
COMMENT ON COLUMN domains.circle.interest_version IS '分类或相关资料变更版本，不随热度、统计更新';
COMMENT ON COLUMN domains.circle.secondary_category_ids IS '创建时识别的辅助分类 UUID 数组，最多三项，仅内部读取';
COMMENT ON COLUMN domains.circle.interest_tags IS '创建时识别的语义标签数组，最多六项，仅内部读取';
COMMENT ON COLUMN domains.smart_search_config.scope IS '模型配置隔离范围：platform 智能搜索，circle-classification 圈子分类';

-- 只初始化完全空的目录，已有站点的自定义、停用及删除决定不受影响。
INSERT INTO domains.category (id, name, slug, sort)
SELECT uuidv7(), seed.name, seed.slug, seed.sort
FROM (VALUES
    ('科技数码', 'tech', 100),
    ('游戏电竞', 'gaming', 95),
    ('生活日常', 'lifestyle', 90),
    ('二次元', 'acg', 85),
    ('影音娱乐', 'entertainment', 80),
    ('流行文化', 'pop-culture', 79),
    ('运动健身', 'sports', 75),
    ('美食寻味', 'food', 70),
    ('萌宠动物', 'pets', 65),
    ('旅行户外', 'travel', 60),
    ('汽车出行', 'cars', 55),
    ('财经投资', 'finance', 50),
    ('职场发展', 'career', 45),
    ('知识科普', 'knowledge', 40),
    ('校园教育', 'education', 38),
    ('阅读文学', 'reading', 35),
    ('摄影摄像', 'photography', 30),
    ('时尚美妆', 'fashion', 25),
    ('艺术设计', 'art', 20),
    ('家居房产', 'home', 15),
    ('亲子育儿', 'parenting', 10),
    ('情感心理', 'emotion', 5),
    ('新闻政治', 'history-politic', 4),
    ('历史人文', 'history-humannity', 3),
    ('其它兴趣', 'others', 2),
    ('小众猎奇', 'niche-exotic', 1)
) AS seed(name, slug, sort)
WHERE NOT EXISTS (SELECT 1 FROM domains.category);
