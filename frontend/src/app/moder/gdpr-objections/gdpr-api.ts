import type {
  CreateGdprObjectionRequest,
  GdprObjectionSourceText,
  GdprObjectionsResponse,
  GetGdprObjectionAffectedPicturesResponse,
  GetGdprObjectionCleanupCandidatesResponse,
  SuppressAuthorRequest,
  SuppressAuthorResponse,
} from '@grpc/spec.pb';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';

@Service()
export class GdprApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/gdpr';
  readonly #objections = this.#base + '/objections';

  public objections(params: () => undefined | {hitsOnly: boolean; page: number}) {
    return httpResource<GdprObjectionsResponse.AsProtobufJSON>(() => {
      const query = params();
      return query && {url: this.#objections, params: query, transferCache: false};
    });
  }

  public candidates(params: () => undefined | {beforeId: string; objectionId: string}) {
    return httpResource<GetGdprObjectionCleanupCandidatesResponse.AsProtobufJSON>(() => {
      const query = params();
      return (
        query && {
          url: this.objection(query.objectionId) + '/cleanup-candidates',
          params: {beforeId: query.beforeId},
          transferCache: false,
        }
      );
    });
  }

  public create(body: CreateGdprObjectionRequest.AsProtobufJSON) {
    return this.#http.post(this.#objections, body);
  }

  public remove(id: string) {
    return this.#http.delete(this.objection(id));
  }

  public acknowledge(id: string, hitCount: string, lastHitTime: string) {
    return this.#http.put(this.objection(id) + '/hit-acknowledgement', {hitCount, lastHitTime});
  }

  public sourceText(id: string) {
    return this.#http.get<GdprObjectionSourceText.AsProtobufJSON>(this.objection(id) + '/source-text', {
      transferCache: false,
    });
  }

  public affectedPictures(id: string) {
    return this.#http.get<GetGdprObjectionAffectedPicturesResponse.AsProtobufJSON>(
      this.objection(id) + '/affected-pictures',
      {transferCache: false},
    );
  }

  public addCandidate(objectionId: string, pictureId: string) {
    return this.#http.post(this.objection(objectionId) + '/cleanup-candidates', {pictureId});
  }

  public resolveCandidate(id: string, foundTime: string) {
    return this.#http.put(this.#base + '/cleanup-candidates/' + encodeURIComponent(id) + '/resolution', {foundTime});
  }

  public suppressAuthor({itemId, ...body}: SuppressAuthorRequest.AsProtobufJSON) {
    return this.#http.post<SuppressAuthorResponse.AsProtobufJSON>(
      this.#base + '/authors/' + encodeURIComponent(itemId) + '/suppression',
      body,
    );
  }

  private objection(id: string) {
    return this.#objections + '/' + encodeURIComponent(id);
  }
}
