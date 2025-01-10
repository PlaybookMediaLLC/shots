CREATE TABLE billings (
  id TEXT PRIMARY KEY NOT NULL,
  timestamp TEXT NOT NULL,
  user_id TEXT NOT NULL,
  stripe_customer TEXT DEFAULT NULL,
  stripe_subscription TEXT DEFAULT NULL,
  usage_seconds INTEGER DEFAULT 0,
  FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
