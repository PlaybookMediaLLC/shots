import AsyncStorage from "@react-native-async-storage/async-storage";
import * as SecureStore from "expo-secure-store";
import { AppState } from "react-native";

import { createClient, type CloudClient } from "@anlg/cloud-client";

import { env, hasCloudEnv } from "@/lib/env";

const firstHostnameLabel = (url: string): string =>
  url
    .replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "")
    .split(/[/:?#]/)[0]!
    .split(".")[0]!;

export const authStorageKey = `sb-${firstHostnameLabel(
  env.cloudUrl || "local",
)}-auth-token`;

const SECURE_CHUNK_SIZE = 1800;
const SECURE_CHUNK_PREFIX = "__anarlog_chunks__:";

function toSecureKey(key: string): string {
  return key.replace(/[^A-Za-z0-9._-]/g, "_");
}

async function readSecureValue(baseKey: string): Promise<string | null> {
  const head = await SecureStore.getItemAsync(baseKey);
  if (head === null) return null;
  if (!head.startsWith(SECURE_CHUNK_PREFIX)) return head;
  const count = Number.parseInt(head.slice(SECURE_CHUNK_PREFIX.length), 10);
  if (!Number.isFinite(count) || count <= 0 || count > 64) return null;
  const parts: string[] = [];
  for (let i = 0; i < count; i += 1) {
    const part = await SecureStore.getItemAsync(`${baseKey}.chunk.${i}`);
    if (part === null) return null;
    parts.push(part);
  }
  return parts.join("");
}

async function deleteSecureValue(baseKey: string): Promise<void> {
  const head = await SecureStore.getItemAsync(baseKey).catch(() => null);
  if (head?.startsWith(SECURE_CHUNK_PREFIX)) {
    const count = Number.parseInt(head.slice(SECURE_CHUNK_PREFIX.length), 10);
    if (Number.isFinite(count) && count > 0 && count <= 64) {
      for (let i = 0; i < count; i += 1) {
        await SecureStore.deleteItemAsync(`${baseKey}.chunk.${i}`).catch(
          () => {},
        );
      }
    }
  }
  await SecureStore.deleteItemAsync(baseKey).catch(() => {});
}

async function writeSecureValue(baseKey: string, value: string): Promise<void> {
  await deleteSecureValue(baseKey);
  if (value.length <= SECURE_CHUNK_SIZE) {
    await SecureStore.setItemAsync(baseKey, value);
    return;
  }
  const chunks: string[] = [];
  for (let offset = 0; offset < value.length; offset += SECURE_CHUNK_SIZE) {
    chunks.push(value.slice(offset, offset + SECURE_CHUNK_SIZE));
  }
  for (let i = 0; i < chunks.length; i += 1) {
    await SecureStore.setItemAsync(`${baseKey}.chunk.${i}`, chunks[i]!);
  }
  await SecureStore.setItemAsync(
    baseKey,
    `${SECURE_CHUNK_PREFIX}${chunks.length}`,
  );
}

export const secureAuthStorage = {
  async getItem(key: string): Promise<string | null> {
    const secureKey = toSecureKey(key);
    const secureValue = await readSecureValue(secureKey);
    if (secureValue !== null) {
      return secureValue;
    }
    const legacy = await AsyncStorage.getItem(key);
    if (legacy !== null) {
      await writeSecureValue(secureKey, legacy).catch(() => {});
      await AsyncStorage.removeItem(key).catch(() => {});
    }
    return legacy;
  },
  async setItem(key: string, value: string): Promise<void> {
    const secureKey = toSecureKey(key);
    await writeSecureValue(secureKey, value);
    await AsyncStorage.removeItem(key).catch(() => {});
  },
  async removeItem(key: string): Promise<void> {
    const secureKey = toSecureKey(key);
    await deleteSecureValue(secureKey);
    await AsyncStorage.removeItem(key).catch(() => {});
  },
};

export const cloudClient: CloudClient | null = hasCloudEnv
  ? createClient(env.cloudUrl, {
      auth: {
        storage: secureAuthStorage,
        storageKey: authStorageKey,
        autoRefreshToken: true,
        persistSession: true,
        detectSessionInUrl: false,
      },
    })
  : null;

if (cloudClient) {
  const client = cloudClient;
  AppState.addEventListener("change", (state) => {
    if (state === "active") {
      void client.auth.startAutoRefresh();
    } else {
      void client.auth.stopAutoRefresh();
    }
  });
}
