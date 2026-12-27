import type {OnInit} from '@angular/core';
import type {ParamMap} from '@angular/router';
import type {InvalidParams} from '@utils/invalid-params.pipe';
import type {PersonSearchSelection} from '@utils/person-search/person-search';
import type {InboxPicture} from 'app/inbox-pictures-grid/inbox-pictures-grid';
import type {Observable} from 'rxjs';

import {HttpClient, HttpErrorResponse, HttpEventType} from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  DestroyRef,
  inject,
  signal,
} from '@angular/core';
import {rxResource, takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField, validate} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemRequest,
  ItemsRequest,
  PictureFields,
  PictureItemFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {browserWindow} from '@utils/browser-window';
import {PersonSearch} from '@utils/person-search/person-search';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {validID} from '@utils/route-param';
import {validateComment} from 'app/comments/validate-comment';
import {errorMessage, isNotFoundError} from 'app/grpc';
import {inboxCropTitle, InboxPicturesGrid, inboxSuggestionKey} from 'app/inbox-pictures-grid/inbox-pictures-grid';
import {ToastsService} from 'app/toasts/toasts.service';
import Keycloak from 'keycloak-js';
import {RemarkModule} from 'ngx-remark';
import {catchError, concat, concatMap, EMPTY, finalize, map, of, Subject, switchMap, tap, throwError} from 'rxjs';
interface UploadProgress {
  errors: string[];
  failed: boolean;
  filename: string;
  percentage: number;
  retry?: () => void;
  success: boolean;
}

interface UploadedCard {
  error: null | string;
  filename: string;
  id: string;
}

function uploadTarget(params: ParamMap) {
  const itemId = params.get('item_id');
  const replace = params.get('replace');
  const perspective = params.get('perspective_id');
  if (['item_id', 'replace', 'perspective_id'].some((key) => params.getAll(key).length > 1)) return null;
  if ((itemId !== null && !validID(itemId)) || (replace !== null && replace !== '0' && !validID(replace))) return null;
  const replacementId = replace === '0' ? null : replace;
  if (itemId && replacementId) return null;
  if (
    perspective !== null &&
    perspective !== '0' &&
    (!itemId || !validID(perspective) || Number(perspective) > 2147483647)
  )
    return null;
  return {itemId, replace: replacementId, perspective};
}

@Component({
  selector: 'app-upload-index',
  imports: [FormField, RouterLink, NgbProgressbar, ResourceStatus, RemarkModule, PersonSearch, InboxPicturesGrid],
  templateUrl: './upload-index.html',
  styleUrl: './upload-index.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadIndex implements OnInit {
  readonly #http = inject(HttpClient);
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  protected readonly auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #keycloak = inject(Keycloak);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #cdr = inject(ChangeDetectorRef);
  readonly #destroyRef = inject(DestroyRef);
  readonly #window = browserWindow();

  protected files: File[] | undefined;
  readonly #note = signal('');
  protected readonly note = form(this.#note, (path) => {
    validate(path, ({value}) => (value().trim() ? validateComment(value()) : undefined));
  });
  protected readonly noteLength = computed(() => Array.from(this.#note().trim()).length);
  protected readonly pendingCards = signal<UploadedCard[]>([]);
  readonly #cardLoads = new Subject<UploadedCard>();
  protected progress: UploadProgress[] = [];
  protected readonly pictures: InboxPicture[] = [];
  protected readonly formHidden = signal(false);
  protected readonly authenticated = this.auth.authenticated;

  protected readonly PictureItemType = PictureItemType;

  // Batch author picked in the form and sent as author_id with every uploaded file.
  protected readonly batchAuthor = signal<null | PersonSearchSelection>(null);

  readonly #params = toSignal(this.#route.queryParamMap, {requireSync: true});
  readonly #target = computed(() => uploadTarget(this.#params()));
  protected readonly selectionResource = rxResource({
    id: `upload-selection-${JSON.stringify(this.#target())}-${this.auth.account() ?? 'anon'}`,
    params: () => (this.auth.account() ? {target: this.#target()} : undefined),
    stream: ({params: {target}}) => {
      if (!target) {
        this.#notFound.report();
        return EMPTY;
      }
      const {replace, itemId} = target;
      if (replace) {
        return this.#picturesApi
          .getPicture(
            new PicturesRequest({
              fields: new PictureFields({nameHtml: true}),
              language: this.#languageService.language,
              options: new PictureListOptions({id: replace}),
            }),
          )
          .pipe(
            map((picture) => ({name: picture.nameHtml, selected: true, replacement: true})),
            catchError((err: unknown) => this.selectionError(err)),
          );
      }
      if (itemId) {
        return this.#itemsClient
          .item(
            new ItemRequest({
              fields: new ItemFields({nameHtml: true}),
              id: itemId,
              language: this.#languageService.language,
            }),
          )
          .pipe(
            map((item) => ({name: item.nameHtml, selected: true, replacement: false})),
            catchError((err: unknown) => this.selectionError(err)),
          );
      }
      return of({name: '', selected: false, replacement: false});
    },
  });

  constructor() {
    this.#cardLoads
      .pipe(
        concatMap((card) => this.loadCard$(card)),
        takeUntilDestroyed(),
      )
      .subscribe();
  }

  private selectionError(error: unknown): Observable<never> {
    if (!isNotFoundError(error)) return throwError(() => error);
    this.#notFound.report();
    return EMPTY;
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.UPLOAD});
  }

  protected doLogin() {
    void this.#keycloak.login({
      locale: this.#languageService.language,
      ...(this.#window && {redirectUri: this.#window.location.href}),
    });
  }

  protected onChange(event: Event) {
    this.files = Array.from((event.target as HTMLInputElement).files ?? []);
    this.#cdr.markForCheck();
  }

  protected submit() {
    const target = this.#target();
    if (
      !target ||
      (!target.itemId && !target.replace) ||
      this.formHidden() ||
      !this.files?.length ||
      this.note().invalid()
    )
      return;
    this.progress = this.progress.filter((row) => row.failed && row.retry);
    this.#cdr.markForCheck();

    this.formHidden.set(true);

    const xhrs: Observable<unknown>[] = [];

    for (const file of this.files) {
      xhrs.push(this.uploadFile$(file, target));
    }

    concat(...xhrs)
      .pipe(
        takeUntilDestroyed(this.#destroyRef),
        finalize(() => {
          this.formHidden.set(false);
          this.files = undefined;
          this.progress = this.progress.filter((row) => row.failed);
          this.#cdr.markForCheck();
        }),
      )
      .subscribe();
  }

  private uploadFile$(file: File, target: NonNullable<ReturnType<typeof uploadTarget>>): Observable<unknown> {
    const progress: UploadProgress = {
      failed: false,
      filename: file.name,
      errors: [],
      percentage: 0,
      success: false,
    };

    this.progress.push(progress);
    this.#cdr.markForCheck();

    if (file.size > 100 * 1024 * 1024) {
      progress.failed = true;
      progress.percentage = 100;
      progress.errors = [$localize`:@@upload-file-size-limit:The maximum file size is 100 MiB.`];
      return EMPTY;
    }

    const {itemId, replace, perspective} = target;
    const formData: FormData = new FormData();
    formData.append('file', file);
    formData.append('request_id', crypto.randomUUID());
    if (this.#note()) {
      formData.append('comment', this.#note());
    }

    if (itemId) {
      formData.append('item_id', itemId);
    }
    if (replace) {
      formData.append('replace_picture_id', replace);
    }
    if (perspective && perspective !== '0') {
      formData.append('perspective_id', perspective);
    }
    const batchAuthor = this.batchAuthor();
    if (batchAuthor) {
      formData.append('author_id', batchAuthor.id);
    }

    const request$ = this.#http
      .request<{id: string}>('POST', '/api/picture', {
        body: formData,
        observe: 'events',
        reportUploadProgress: true,
      })
      .pipe(
        switchMap((event) => {
          if (event.type === HttpEventType.UploadProgress) {
            if (event.total) {
              progress.percentage = Math.floor(100 * (event.loaded / event.total));
            }

            this.#cdr.markForCheck();
            return EMPTY;
          }

          if (event.type === HttpEventType.Response) {
            if (!event.body?.id) {
              return throwError(() => new Error('Missing picture ID in upload response'));
            }

            progress.percentage = 100;
            progress.success = true;
            delete progress.retry;
            this.#cdr.markForCheck();

            const card = {id: event.body.id, filename: file.name, error: null};
            this.pendingCards.update((cards) => [...cards, card]);
            this.#cardLoads.next(card);
          }

          return EMPTY;
        }),
        catchError((error: unknown) => {
          progress.percentage = 100;
          progress.failed = true;
          if (
            error instanceof HttpErrorResponse &&
            error.status >= 300 &&
            ![408, 425, 429, 500, 502, 503, 504].includes(error.status)
          )
            delete progress.retry;
          const body =
            error instanceof HttpErrorResponse ? (error.error as null | {invalid_params?: InvalidParams}) : null;
          progress.errors = Object.values(body?.invalid_params ?? {}).flatMap((field) => Object.values(field));
          if (!progress.errors.length) this.#toastService.handleError(error);
          this.#cdr.markForCheck();
          return EMPTY;
        }),
      );
    progress.retry = () => {
      if (!progress.failed || this.formHidden()) return;
      progress.failed = false;
      progress.percentage = 0;
      progress.errors = [];
      this.formHidden.set(true);
      request$
        .pipe(
          takeUntilDestroyed(this.#destroyRef),
          finalize(() => {
            this.formHidden.set(false);
          }),
        )
        .subscribe();
    };
    return request$;
  }

  protected dismissRetry(row: UploadProgress): void {
    if (row.failed && row.retry) this.progress = this.progress.filter((entry) => entry !== row);
  }

  protected batchIncomplete(): boolean {
    return (
      this.formHidden() || this.pendingCards().length > 0 || this.progress.some((row) => row.failed && !!row.retry)
    );
  }

  protected retryCard(card: UploadedCard): void {
    if (card.error === null) return;
    card.error = null;
    this.#cardLoads.next(card);
  }

  private loadCard$(card: UploadedCard): Observable<unknown> {
    return this.#picturesApi
      .getPicture(
        new PicturesRequest({
          fields: new PictureFields({
            authorSuggestions: true,
            commentsCount: true,
            image: true,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            pictureItem: new PictureItemsRequest({
              fields: new PictureItemFields({item: new ItemsRequest({fields: new ItemFields({nameHtml: true})})}),
              options: new PictureItemListOptions(),
            }),
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: this.#languageService.language,
          options: new PictureListOptions({id: card.id}),
        }),
      )
      .pipe(
        tap((picture) => {
          this.pendingCards.update((cards) => cards.filter((entry) => entry !== card));

          const pictureItems = picture.pictureItems?.items ?? [];
          const authorItem = pictureItems.find(
            (pictureItem) => pictureItem.type === PictureItemType.PICTURE_ITEM_AUTHOR,
          );
          const contentItem = pictureItems.find(
            (pictureItem) => pictureItem.type === PictureItemType.PICTURE_ITEM_CONTENT,
          );
          const suggestions = picture.authorSuggestions ?? [];

          this.pictures.push({
            author: authorItem?.item ? {id: authorItem.itemId, nameHtml: authorItem.item.nameHtml} : null,
            authorSuggestions: suggestions,
            contentItemId: contentItem ? contentItem.itemId : null,
            cropTitle: inboxCropTitle(picture.image),
            perspectiveId: contentItem?.perspectiveId ?? 0,
            picture,
            suggestionKey: inboxSuggestionKey(suggestions),
          });
          this.#cdr.markForCheck();
        }),
        catchError((error: unknown) => {
          card.error = errorMessage(error);
          this.#cdr.markForCheck();
          return EMPTY;
        }),
      );
  }

  protected onBatchAuthorSelected(selection: PersonSearchSelection): void {
    this.batchAuthor.set(selection);
  }

  protected clearBatchAuthor(): void {
    this.batchAuthor.set(null);
  }
}
