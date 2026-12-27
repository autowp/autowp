import type {ResourceRef} from '@angular/core';
import type {ModerVoteTemplate} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Injector, Service, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {AuthService, Role} from '@services/auth-service';
import {PictureActionsApi} from '@services/picture-actions-api';
import {map, tap} from 'rxjs';
export interface APIPictureModerVoteTemplatePostData {
  name: string;
  vote: number;
}

@Service()
export class APIPictureModerVoteTemplateService {
  readonly #auth = inject(AuthService);
  readonly #pictureActions = inject(PictureActionsApi);

  readonly #injector = inject(Injector);
  readonly #moder = this.#auth.hasRole(Role.MODER);
  readonly #revision = signal(0);
  #templatesResource: ResourceRef<ModerVoteTemplate.AsProtobufJSON[] | undefined> | undefined;

  public getTemplatesResource(): ResourceRef<ModerVoteTemplate.AsProtobufJSON[] | undefined> {
    // Creating a template without reading the list must not trigger a background read.
    this.#templatesResource ??= rxResource({
      injector: this.#injector,
      // Moderator-only data is never fetched on the anonymous server render.
      params: () => (this.#moder() ? {subject: this.#auth.subject(), revision: this.#revision()} : undefined),
      stream: () => this.#pictureActions.templates().pipe(map((response) => response.items ?? [])),
    });
    return this.#templatesResource;
  }

  private patch(
    subject: string | undefined,
    update: (items: ModerVoteTemplate.AsProtobufJSON[]) => ModerVoteTemplate.AsProtobufJSON[],
  ): void {
    const resource = this.#templatesResource;
    if (!resource || !subject || subject !== this.#auth.subject() || !this.#moder()) return;
    if (resource.isLoading() || !resource.hasValue()) {
      // Cancel a list read that started before the mutation committed.
      this.#revision.update((revision) => revision + 1);
      return;
    }
    resource.set(update(resource.value()));
  }

  remember(subject: string | undefined, template: ModerVoteTemplate.AsProtobufJSON): void {
    if (template.id === '0') return;
    this.patch(subject, (items) =>
      [...items.filter((item) => item.id !== template.id), template].sort(
        (a, b) => a.message.localeCompare(b.message) || a.id.localeCompare(b.id, 'en', {numeric: true}),
      ),
    );
  }

  public deleteTemplate$(id: string): Observable<object> {
    const subject = this.#auth.subject();
    return this.#pictureActions.deleteTemplate(id).pipe(
      tap(() => {
        this.patch(subject, (items) => items.filter((item) => item.id !== id));
      }),
    );
  }

  public createTemplate$(template: APIPictureModerVoteTemplatePostData): Observable<ModerVoteTemplate.AsProtobufJSON> {
    const subject = this.#auth.subject();
    return this.#pictureActions.createTemplate(template.name.trim(), template.vote).pipe(
      tap((saved) => {
        this.remember(subject, saved);
      }),
    );
  }
}
