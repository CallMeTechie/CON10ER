import createClient from 'openapi-fetch';
import type { components, paths } from './schema';

/** Typed client for the CON10ER API, generated from api/openapi.yaml. */
export const api = createClient<paths>({ baseUrl: '/api/v1' });

export type SystemInfo = components['schemas']['SystemInfo'];
export type Health = components['schemas']['Health'];
export type ApiError = components['schemas']['Error'];
