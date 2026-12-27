import type {
  ModerVoteTemplate,
  ModerVoteTemplates,
  PicturesUserSummary,
  PicturesVoteSummary,
  UpdateModerVoteResponse,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';

@Service()
export class PictureActionsApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';
  readonly #templates = this.#base + '/moderation/vote-templates';
  private picture(id: string) {
    return this.#base + '/pictures/' + encodeURIComponent(id);
  }

  templates() {
    return this.#http.get<ModerVoteTemplates.AsProtobufJSON>(this.#templates, {transferCache: false});
  }
  deleteTemplate(id: string) {
    return this.#http.delete(this.#templates + '/' + encodeURIComponent(id));
  }
  createTemplate(message: string, vote: number) {
    return this.#http.post<ModerVoteTemplate.AsProtobufJSON>(this.#templates, {message, vote});
  }
  moderate(id: string, reason: string, vote: number, save: boolean) {
    return this.#http.put<UpdateModerVoteResponse.AsProtobufJSON>(this.picture(id) + '/moderator-votes/me', {
      reason,
      vote,
      save,
    });
  }
  cancelVote(id: string) {
    return this.#http.delete(this.picture(id) + '/moderator-votes/me');
  }
  summary() {
    return this.#http.get<PicturesUserSummary.AsProtobufJSON>(this.#base + '/account/picture-summary', {
      transferCache: false,
    });
  }
  vote(id: string, value: number) {
    return this.#http.put<PicturesVoteSummary.AsProtobufJSON>(this.picture(id) + '/votes/me', {value});
  }
  view(id: string) {
    return this.#http.post(this.picture(id) + '/views', null);
  }
  normalize(id: string) {
    return this.#http.post(this.picture(id) + '/normalization', null);
  }
  flop(id: string) {
    return this.#http.post(this.picture(id) + '/horizontal-flip', null);
  }
  correctFileNames(id: string) {
    return this.#http.post(this.picture(id) + '/filename-correction', null);
  }
  repair(id: string) {
    return this.#http.post(this.picture(id) + '/repair', null);
  }
  deleteSimilar(id: string, similarId: string) {
    return this.#http.delete(this.picture(id) + '/similar/' + encodeURIComponent(similarId));
  }
  acceptReplacement(id: string) {
    return this.#http.put(this.picture(id) + '/replacement/acceptance', null);
  }
  clearReplacement(id: string) {
    return this.#http.delete(this.picture(id) + '/replacement');
  }
}
