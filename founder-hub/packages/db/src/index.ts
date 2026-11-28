import { drizzle } from "drizzle-orm/sqlite-proxy";

import type { DrizzleProxyClient } from "@anlg/db-runtime";

import * as schema from "./schema";

export function createDb(client: DrizzleProxyClient) {
  const db = drizzle(
    async (sql, params, method) => {
      try {
        const result = await client.executeProxy(sql, params, method);
        if (
          method === "get" &&
          Array.isArray(result.rows) &&
          result.rows.length === 0
        ) {
          return { rows: undefined as unknown as unknown[] };
        }
        return result;
      } catch (error) {
        console.error("[drizzle-proxy]", method, sql, error);
        throw error;
      }
    },
    { schema },
  );

  db.transaction = (() => {
    throw new Error(
      "db.transaction() is not supported over pooled executeProxy; use executeTransaction() instead.",
    );
  }) as typeof db.transaction;

  return db;
}

export * from "./schema";
export { eq, and, or, desc, asc, sql, count, max, ne } from "drizzle-orm";
