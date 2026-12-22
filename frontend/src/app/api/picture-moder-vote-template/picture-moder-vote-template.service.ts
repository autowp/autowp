import type {ResourceRef} from '@angular/core';
import type {Observable} from 'rxjs';

import {inject, Injector, Service, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {DeleteModerVoteTemplateRequest, ModerVoteTemplate} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {map, tap} from 'rxjs';
export interface APIPictureModerVoteTemplatePostData {
  name: string;
  vote: number;
}

@Service()
export class APIPictureModerVoteTemplateService {
  readonly #auth = inject(AuthService);
  readonly #pictures = inject(PicturesClient);

  readonly #injector = inject(Injector);
  readonly #moder = this.#auth.hasRole(Role.MODER);
  readonly #revision = signal(0);
  #templatesResource: ResourceRef<ModerVoteTemplate[] | undefined> | undefined;

  public getTemplatesResource(): ResourceRef<ModerVoteTemplate[] | undefined> {
    // Creating a template without reading the list must not trigger a background read.
    this.#templatesResource ??= rxResource({
      injector: this.#injector,
      // Moderator-only data is never fetched on the anonymous server render.
      params: () => (this.#moder() ? {subject: this.#auth.subject(), revision: this.#revision()} : undefined),
      stream: () => this.#pictures.getModerVoteTemplates(new Empty()).pipe(map((response) => response.items ?? [])),
    });
    return this.#templatesResource;
  }

  private patch(subject: string | undefined, update: (items: ModerVoteTemplate[]) => ModerVoteTemplate[]): void {
    const resource = this.#templatesResource;
    if (!resource || !subject || subject !== this.#auth.subject() || !this.#moder()) return;
    if (resource.isLoading() || !resource.hasValue()) {
      // Cancel a list read that started before the mutation committed.
      this.#revision.update((revision) => revision + 1);
      return;
    }
    resource.set(update(resource.value()));
  }

  remember(subject: string | undefined, template: ModerVoteTemplate): void {
    if (template.id === '0') return;
    this.patch(subject, (items) =>
      [...items.filter((item) => item.id !== template.id), template].sort(
        (a, b) => a.message.localeCompare(b.message) || a.id.localeCompare(b.id, 'en', {numeric: true}),
      ),
    );
  }

  public deleteTemplate$(id: string): Observable<Empty> {
    const subject = this.#auth.subject();
    return this.#pictures.deleteModerVoteTemplate(new DeleteModerVoteTemplateRequest({id})).pipe(
      tap(() => {
        this.patch(subject, (items) => items.filter((item) => item.id !== id));
      }),
    );
  }

  public createTemplate$(template: APIPictureModerVoteTemplatePostData): Observable<ModerVoteTemplate> {
    const subject = this.#auth.subject();
    return this.#pictures
      .createModerVoteTemplate(new ModerVoteTemplate({message: template.name.trim(), vote: template.vote}))
      .pipe(
        tap((saved) => {
          this.remember(subject, saved);
        }),
      );
  }
}
