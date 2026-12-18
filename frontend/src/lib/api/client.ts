/**
 * The API client: one module per area, re-exported here so callers import from one place.
 * The request plumbing and the stored session live in http.ts.
 */
export { persistStoredSession, clearStoredSession, hasStoredSession } from './http';
export * from './setup';
export * from './account';
export * from './admin';
export * from './roms';
export * from './libraries';
export * from './uploads';
export * from './dat';
