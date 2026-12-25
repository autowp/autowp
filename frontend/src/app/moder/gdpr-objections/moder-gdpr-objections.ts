import type {OnInit, WritableSignal} from '@angular/core';
import type {GdprObjection} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, email, form, FormField, submit} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {
  AcknowledgeGdprObjectionHitRequest,
  CreateGdprObjectionRequest,
  DeleteGdprObjectionRequest,
  GetGdprObjectionAffectedPicturesRequest,
  GetGdprObjectionSourceTextRequest,
  GetGdprObjectionsRequest,
} from '@grpc/spec.pb';
import {AutowpClient} from '@grpc/spec.pbsc';
import {AuthService, Role} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import {maxCodePoints} from '@utils/max-code-points';
import {requiredText} from '@utils/required-text';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {timestampToDate} from '@utils/timestamp';
import {defer, EMPTY, firstValueFrom, map, switchMap} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {ToastsService} from '../../toasts/toasts.service';
import {CleanupCandidates} from './cleanup-candidates';

interface ObjectionInList {
  readonly acting: WritableSignal<boolean>;
  readonly affectedPictureIdentities: WritableSignal<null | string[]>;
  readonly affectedPictureIds: WritableSignal<null | string[]>;
  readonly affectedPicturesLoading: WritableSignal<boolean>;
  readonly objection: GdprObjection;
  readonly sourceText: WritableSignal<null | string>;
  readonly sourceTextLoading: WritableSignal<boolean>;
}

@Component({
  selector: 'app-moder-gdpr-objections',
  imports: [CleanupCandidates, ResourceStatus, FormField, RouterLink, Paginator, DatePipe],
  templateUrl: './moder-gdpr-objections.html',
  styleUrl: './moder-gdpr-objections.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerGdprObjections implements OnInit {
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #autowpClient = inject(AutowpClient);
  readonly #toasts = inject(ToastsService);
  readonly #auth = inject(AuthService);
  readonly #window = browserWindow();

  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  readonly #hitsOnly = signal(false);
  protected readonly hitsOnly = form(this.#hitsOnly);

  readonly hitsFilter = input(false, {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'hits_only',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) === '1',
  });

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});
  protected readonly dataResource = rxResource({
    params: () => [this.hitsFilter(), this.page()] as const,
    stream: ({params: [hitsOnly, page]}) =>
      defer(() => {
        this.#hitsOnly.set(hitsOnly);

        return this.#autowpClient.getGdprObjections(new GetGdprObjectionsRequest({hitsOnly, page}));
      }).pipe(
        map((response) => {
          return {
            objections: (response.items ?? []).map((objection): ObjectionInList => {
              return {
                acting: signal(false),
                affectedPictureIdentities: signal(null),
                affectedPictureIds: signal(null),
                affectedPicturesLoading: signal(false),
                objection,
                sourceText: signal(null),
                sourceTextLoading: signal(false),
              };
            }),
            paginator: response.paginator,
          };
        }),
      ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  readonly #model = signal({contactEmail: '', names: '', note: '', reference: '', sourceText: ''});
  protected readonly createForm = form(this.#model, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
    email(path.contactEmail);
    maxCodePoints(path.contactEmail, 255);
    requiredText(path.names);
    maxCodePoints(path.note, 4000);
    requiredText(path.reference);
    maxCodePoints(path.reference, 255);
  });

  protected readonly timestampToDate = timestampToDate;

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_GDPR_OBJECTIONS,
    });
  }

  protected setFilter(): void {
    void this.#router.navigate([], {
      queryParams: {
        hits_only: this.#hitsOnly() ? '1' : null,
        page: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected create(): void {
    void submit(this.createForm, async () => {
      const value = this.#model();
      const names = value.names
        .split('\n')
        .map((name) => name.trim())
        .filter((name) => name !== '');

      try {
        await firstValueFrom(
          this.#autowpClient.createGdprObjection(
            new CreateGdprObjectionRequest({
              contactEmail: value.contactEmail.trim(),
              names,
              note: value.note.trim(),
              reference: value.reference.trim(),
              sourceText: value.sourceText.trim(),
            }),
          ),
        );

        this.createForm().reset({contactEmail: '', names: '', note: '', reference: '', sourceText: ''});
        this.dataResource.reload();
      } catch (error: unknown) {
        this.#toasts.handleError(error);
      }
    });
  }

  protected acknowledge(row: ObjectionInList): void {
    if (row.acting() || !row.objection.lastHitTime) {
      return;
    }

    row.acting.set(true);

    this.#autowpClient
      .acknowledgeGdprObjectionHit(
        new AcknowledgeGdprObjectionHitRequest({
          id: row.objection.id,
          hitCount: row.objection.hitCount,
          lastHitTime: row.objection.lastHitTime,
        }),
      )
      .pipe(
        switchMap(() => {
          this.dataResource.reload();
          return EMPTY;
        }),
      )
      .subscribe({
        error: (error: unknown) => {
          row.acting.set(false);
          this.dataResource.reload();
          this.#toasts.handleError(error);
        },
      });
  }

  protected delete(row: ObjectionInList): void {
    if (row.acting()) {
      return;
    }

    row.acting.set(true);

    this.#autowpClient.deleteGdprObjection(new DeleteGdprObjectionRequest({id: row.objection.id})).subscribe({
      error: (error: unknown) => {
        row.acting.set(false);
        this.#toasts.handleError(error);
      },
      next: () => {
        this.dataResource.reload();
      },
    });
  }

  protected loadSourceText(row: ObjectionInList): void {
    if (row.sourceTextLoading() || row.sourceText() !== null) {
      return;
    }

    row.sourceTextLoading.set(true);

    this.#autowpClient
      .getGdprObjectionSourceText(new GetGdprObjectionSourceTextRequest({id: row.objection.id}))
      .subscribe({
        error: (error: unknown) => {
          row.sourceTextLoading.set(false);
          this.#toasts.handleError(error);
        },
        next: (response) => {
          row.sourceTextLoading.set(false);
          row.sourceText.set(response.text || $localize`(empty)`);
        },
      });
  }

  protected loadAffectedPictures(row: ObjectionInList): void {
    if (row.affectedPicturesLoading() || row.affectedPictureIds() !== null) {
      return;
    }

    row.affectedPicturesLoading.set(true);

    this.#autowpClient
      .getGdprObjectionAffectedPictures(new GetGdprObjectionAffectedPicturesRequest({id: row.objection.id}))
      .subscribe({
        error: (error: unknown) => {
          row.affectedPicturesLoading.set(false);
          this.#toasts.handleError(error);
        },
        next: (response) => {
          row.affectedPicturesLoading.set(false);
          row.affectedPictureIds.set(response.pictureIds);
          row.affectedPictureIdentities.set(response.pictureIdentities);
        },
      });
  }

  // Requesters who ask what was published under their name (GDPR Art. 15) want links they can
  // actually open, not the /moder/pictures ids shown above - those are moderator-only and would
  // 404 (or worse, expose the admin UI) for an outside visitor. The public route is
  // /picture/:identity, not :id - an id-based link 404s, since Picture.Identity isn't the id.
  // window.location.origin matches whichever language domain the moderator is currently on.
  protected copyAffectedPictureLinks(pictureIdentities: string[]): void {
    const window = this.#window;
    if (!window?.navigator.clipboard) {
      this.#toasts.error($localize`Could not copy to clipboard.`);
      return;
    }

    const origin = window.location.origin;
    const links = pictureIdentities.map((identity) => `${origin}/picture/${identity}`).join('\n');

    window.navigator.clipboard.writeText(links).then(
      () => {
        this.#toasts.success($localize`Links copied to clipboard.`);
      },
      () => {
        this.#toasts.error($localize`Could not copy to clipboard.`);
      },
    );
  }
}
