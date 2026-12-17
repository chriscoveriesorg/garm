import { describe, it, expect, vi } from 'vitest';
import { GeneratedGarmApiClient } from './generated-client';
import type { Configuration } from './generated/index';

type InternalApiClient = {
  configuration?: Configuration;
};

type InternalGarmClient = {
  config: Configuration;
  hooksApi: InternalApiClient;
  templatesApi: InternalApiClient;
  proxiesApi: InternalApiClient;
  objectsApi: InternalApiClient;
  toolsApi: InternalApiClient;
  isDevelopmentMode: () => boolean;
};

describe('GeneratedGarmApiClient.setToken', () => {
  it('recreates templatesApi, proxiesApi, objectsApi, and toolsApi with the updated configuration', () => {
    const client = new GeneratedGarmApiClient('http://localhost:8080');
    const internal = client as unknown as InternalGarmClient;

    const initialConfig = internal.config;
    const initialTemplatesApi = internal.templatesApi;
    const initialProxiesApi = internal.proxiesApi;
    const initialObjectsApi = internal.objectsApi;
    const initialToolsApi = internal.toolsApi;

    vi.spyOn(internal, 'isDevelopmentMode').mockReturnValue(true);
    client.setToken('fresh-jwt-token');

    expect(internal.config).not.toBe(initialConfig);
    expect(internal.config.baseOptions?.withCredentials).toBe(false);

    const apiClients: Array<[string, InternalApiClient, InternalApiClient]> = [
      ['templatesApi', internal.templatesApi, initialTemplatesApi],
      ['proxiesApi', internal.proxiesApi, initialProxiesApi],
      ['objectsApi', internal.objectsApi, initialObjectsApi],
      ['toolsApi', internal.toolsApi, initialToolsApi],
    ];

    for (const [, current, initial] of apiClients) {
      expect(current).not.toBe(initial);
      expect(current.configuration).toBe(internal.config);
      expect(current.configuration).toBe(internal.hooksApi.configuration);
      expect(current.configuration?.baseOptions?.withCredentials).toBe(false);
      const tokenProvider = current.configuration?.accessToken;
      expect(typeof tokenProvider).toBe('function');
      if (typeof tokenProvider === 'function') {
        expect(tokenProvider()).toBe('fresh-jwt-token');
      }
    }
  });
});
