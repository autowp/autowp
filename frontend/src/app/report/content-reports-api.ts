import type {
  ContentReportsRequest,
  ContentReportsResponse,
  CreateContentReportRequest,
  ResolveContentReportRequest,
} from '@grpc/models';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';

@Service()
export class ContentReportsApi {
  readonly #http = inject(HttpClient);
  readonly #url = inject(API_ORIGIN) + '/api/v3/content-reports';

  public create(
    body: Partial<Omit<CreateContentReportRequest, 'entityType'>> & Pick<CreateContentReportRequest, 'entityType'>,
  ) {
    return this.#http.post(this.#url, body);
  }

  public list(params: () => Pick<ContentReportsRequest, 'entityType' | 'page' | 'status'> | undefined) {
    return httpResource<ContentReportsResponse>(() => {
      const query = params();
      return query && {url: this.#url, params: query, transferCache: false};
    });
  }

  public resolve({id, ...body}: ResolveContentReportRequest) {
    return this.#http.put(this.#url + '/' + encodeURIComponent(id) + '/resolution', body);
  }
}
