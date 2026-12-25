import type {DoCheck} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {Image, PictureAuthorSuggestion} from '@grpc/spec.pb';
import type {PersonSearchSelection} from '@utils/person-search/person-search';
import type {Observable} from 'rxjs';

import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  inject,
  Injector,
  input,
  signal,
} from '@angular/core';
import {disabled, form, FormField, submit} from '@angular/forms/signals';
import {
  CreatePictureItemRequest,
  DeletePictureItemRequest,
  Picture,
  PictureFields,
  PictureItemType,
  PictureLicense,
  PictureListOptions,
  PicturesRequest,
  SetPictureItemItemIDRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {NgbModal} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {LicenseBadge, pictureLicenseOptions} from '@utils/license-badge/license-badge';
import {LicenseHelpModal} from '@utils/license-help-modal/license-help-modal';
import {maxCodePoints} from '@utils/max-code-points';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {PersonSearch} from '@utils/person-search/person-search';
import {getPictureLicenseTranslation, pictureLicenseRequiresSourceUrl} from '@utils/translations';
import {isNotFoundError} from 'app/grpc';
import {Thumbnail} from 'app/thumbnail/thumbnail/thumbnail';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, EMPTY, finalize, firstValueFrom, map, merge, of, switchMap, tap, toArray} from 'rxjs';

import {UploadCrop} from '../upload/crop/upload-crop';

export interface InboxPicture {
  author: null | {id: string; nameHtml: string};
  authorSuggestions: PictureAuthorSuggestion[];
  // item_id of the CONTENT picture-item the perspective is set on; null when the picture has none.
  contentItemId: null | string;
  cropTitle: string;
  perspectiveId: number;
  picture: Picture;
  suggestionKey: string;
}

interface CascadeState {
  authorName: string;
  itemId: string;
  key: string;
  pictureIds: string[];
}

// A stable key for a picture's set of EXIF-derived author candidates, so a batch of photos that
// resolved to the same candidates can share one decision.
export const inboxSuggestionKey = (suggestions: PictureAuthorSuggestion[]): string =>
  suggestions
    .map((suggestion) => suggestion.itemId)
    .sort((a, b) => a.localeCompare(b))
    .join('|');

export const inboxCropTitle = (image: Image | undefined): string => {
  if (!(image?.cropWidth && image.cropHeight)) {
    return '';
  }
  const cropSize = `${image.cropWidth}×${image.cropHeight}+${image.cropLeft}+${image.cropTop}`;
  return $localize`cropped to ${cropSize}`;
};

// Above this many photos, the "applied to N others" banner stays until dismissed rather than
// being a quick confirmation the uploader might miss.
const cascadeStickyThreshold = 20;

@Component({
  selector: 'app-inbox-pictures-grid',
  imports: [Thumbnail, PersonSearch, LicenseBadge, FormField],
  templateUrl: './inbox-pictures-grid.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class InboxPicturesGrid implements DoCheck {
  readonly #modalService = inject(NgbModal);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);
  readonly #cdr = inject(ChangeDetectorRef);
  readonly #injector = inject(Injector);

  readonly pictures = input.required<InboxPicture[]>();

  protected readonly PictureItemType = PictureItemType;

  protected readonly licenseOptions: {label: string; value: PictureLicense}[] = pictureLicenseOptions.map((value) => ({
    label: getPictureLicenseTranslation(value.toString()),
    value,
  }));

  protected readonly batchAuthor = signal<null | PersonSearchSelection>(null);
  protected readonly cascade = signal<CascadeState | null>(null);
  protected readonly undoingCascade = signal(false);
  protected readonly cascadeSticky = signal(false);
  protected readonly editingAuthor = signal<null | string>(null);

  readonly #batchModel = signal({license: String(PictureLicense.PICTURE_LICENSE_ALL_RIGHTS_RESERVED), sourceUrl: ''});
  protected readonly batchForm = form(this.#batchModel, (path) => {
    maxCodePoints(path.sourceUrl, 500);
    disabled(path, {when: ({state}) => state.submitting()});
  });
  protected readonly batchLicense = computed(() =>
    numericEnumValue(PictureLicense, Number(this.#batchModel().license), PictureLicense.PICTURE_LICENSE_UNKNOWN),
  );
  protected readonly batchSourceUrl = computed(() => this.#batchModel().sourceUrl);
  protected readonly licenseForms = new Map<string, FieldTree<{license: string; sourceUrl: string}>>();
  protected readonly editingLicense = signal<null | string>(null);

  // suggestionKey → chosen person: once a suggestion is accepted on one photo, every later photo
  // with the identical candidate set gets the same author without asking again.
  readonly #batchAuthorChoice = new Map<string, {id: string; nameHtml: string}>();
  readonly #seen = new Set<string>();

  ngDoCheck(): void {
    let added = false;

    for (const upload of this.pictures()) {
      if (this.#seen.has(upload.picture.id)) {
        continue;
      }
      this.licenseForms.set(
        upload.picture.id,
        form(
          signal({license: String(upload.picture.license), sourceUrl: upload.picture.sourceUrl}),
          (path) => {
            maxCodePoints(path.sourceUrl, 500);
            disabled(path, {when: ({state}) => state.submitting() || this.batchForm().submitting()});
          },
          {injector: this.#injector},
        ),
      );
      this.#seen.add(upload.picture.id);
      this.#applyBatchChoice(upload);
      added = true;
    }

    if (added) {
      // The upload page grows the same `pictures` array in place, so its reference never changes
      // and this OnPush view would otherwise never re-render the new cards.
      this.#cdr.markForCheck();
    }
  }

  #linkAuthor$(pictureId: string, itemId: string): Observable<unknown> {
    return this.#picturesClient
      .createPictureItem(new CreatePictureItemRequest({itemId, pictureId, type: PictureItemType.PICTURE_ITEM_AUTHOR}))
      .pipe(
        catchError((response: unknown) => {
          this.#toastService.handleError(response);
          return EMPTY;
        }),
      );
  }

  #unlinkAuthor$(pictureId: string, itemId: string): Observable<unknown> {
    return this.#picturesClient
      .deletePictureItem(new DeletePictureItemRequest({itemId, pictureId, type: PictureItemType.PICTURE_ITEM_AUTHOR}))
      .pipe(
        catchError((response: unknown) => {
          if (isNotFoundError(response)) return of(undefined);
          this.#toastService.handleError(response);
          return EMPTY;
        }),
      );
  }

  #applyBatchChoice(upload: InboxPicture): void {
    if (upload.author || upload.suggestionKey === '') {
      return;
    }

    const choice = this.#batchAuthorChoice.get(upload.suggestionKey);
    if (!choice) {
      return;
    }

    this.#linkAuthor$(upload.picture.id, choice.id).subscribe(() => {
      upload.author = {id: choice.id, nameHtml: choice.nameHtml};
      this.#cdr.markForCheck();
    });
  }

  protected pickSuggestion(upload: InboxPicture, suggestion: PictureAuthorSuggestion): void {
    const nameHtml = suggestion.item?.nameHtml ?? '';
    const itemId = suggestion.itemId;

    this.#linkAuthor$(upload.picture.id, itemId)
      .pipe(
        tap(() => {
          upload.author = {id: itemId, nameHtml};
          this.#cdr.markForCheck();
        }),
        switchMap(() => {
          if (upload.suggestionKey === '') {
            return EMPTY;
          }

          this.#batchAuthorChoice.set(upload.suggestionKey, {id: itemId, nameHtml});

          const affected = this.pictures().filter(
            (other) => other !== upload && !other.author && other.suggestionKey === upload.suggestionKey,
          );
          if (affected.length === 0) {
            return EMPTY;
          }

          return merge(
            ...affected.map((other) =>
              this.#linkAuthor$(other.picture.id, itemId).pipe(
                tap(() => {
                  other.author = {id: itemId, nameHtml};
                  this.#cdr.markForCheck();
                }),
                map(() => other.picture.id),
              ),
            ),
          ).pipe(
            toArray(),
            tap((pictureIds) => {
              if (!pictureIds.length) return;
              this.cascade.set({
                authorName: nameHtml,
                itemId,
                key: upload.suggestionKey,
                pictureIds,
              });
              this.cascadeSticky.set(pictureIds.length > cascadeStickyThreshold);
              this.#cdr.markForCheck();
            }),
          );
        }),
      )
      .subscribe();
  }

  protected chooseAuthor(upload: InboxPicture, selection: PersonSearchSelection): void {
    this.editingAuthor.set(null);

    const source$ = upload.author
      ? this.#picturesClient.setPictureItemItemID(
          new SetPictureItemItemIDRequest({
            pictureId: upload.picture.id,
            itemId: upload.author.id,
            newItemId: selection.id,
            type: PictureItemType.PICTURE_ITEM_AUTHOR,
          }),
        )
      : this.#linkAuthor$(upload.picture.id, selection.id);

    source$.subscribe({
      error: (error: unknown) => {
        this.#toastService.handleError(error);
      },
      next: () => {
        upload.author = {id: selection.id, nameHtml: selection.nameHtml};
        this.#cdr.markForCheck();
      },
    });
  }

  protected clearAuthor(upload: InboxPicture): void {
    if (!upload.author) {
      return;
    }

    const {id} = upload.author;
    this.#unlinkAuthor$(upload.picture.id, id).subscribe(() => {
      upload.author = null;
      this.#cdr.markForCheck();
    });
  }

  protected applyAuthorToAll(): void {
    const choice = this.batchAuthor();
    if (!choice) {
      return;
    }

    for (const upload of this.pictures()) {
      if (upload.author) {
        continue;
      }
      this.#linkAuthor$(upload.picture.id, choice.id).subscribe(() => {
        upload.author = {id: choice.id, nameHtml: choice.nameHtml};
        this.#cdr.markForCheck();
      });
    }
  }

  protected undoCascade(): void {
    const state = this.cascade();
    if (!state || this.undoingCascade()) return;

    this.#batchAuthorChoice.delete(state.key);
    this.undoingCascade.set(true);
    const targets = this.pictures().filter(
      (upload) => upload.author?.id === state.itemId && state.pictureIds.includes(upload.picture.id),
    );
    merge(
      ...targets.map((upload) =>
        this.#unlinkAuthor$(upload.picture.id, state.itemId).pipe(
          map(() => {
            if (upload.author?.id === state.itemId) upload.author = null;
            this.#cdr.markForCheck();
            return upload.picture.id;
          }),
        ),
      ),
    )
      .pipe(
        toArray(),
        finalize(() => {
          this.undoingCascade.set(false);
        }),
      )
      .subscribe((removed) => {
        if (this.cascade() !== state) return;
        const succeeded = new Set(removed);
        const pictureIds = targets.map((upload) => upload.picture.id).filter((id) => !succeeded.has(id));
        if (pictureIds.length) this.cascade.set({...state, pictureIds});
        else this.dismissCascade();
      });
  }

  protected dismissCascade(): void {
    this.cascade.set(null);
    this.cascadeSticky.set(false);
  }

  protected onBatchAuthorSelected(selection: PersonSearchSelection): void {
    this.batchAuthor.set(selection);
  }

  protected clearBatchAuthor(): void {
    this.batchAuthor.set(null);
  }

  protected toggleEditAuthor(pictureId: string): void {
    this.editingAuthor.update((current) => (current === pictureId ? null : pictureId));
  }

  protected licenseNeedsSource(license: PictureLicense, sourceUrl: string): boolean {
    return pictureLicenseRequiresSourceUrl(license.toString()) && sourceUrl.trim() === '';
  }

  protected showLicenseHelp(): void {
    this.#modalService.open(LicenseHelpModal, {centered: true, size: 'lg'});
  }

  #updateLicense$(pictureId: string, license: PictureLicense, sourceUrl?: string): Observable<unknown> {
    return this.#picturesClient.updatePicture(
      new UpdatePictureRequest({
        picture: new Picture({id: pictureId, license, sourceUrl}),
        updateMask: new FieldMask({paths: sourceUrl === undefined ? ['license'] : ['license', 'source_url']}),
      }),
    );
  }

  protected rowLicenseNeedsSource(field: FieldTree<{license: string; sourceUrl: string}>): boolean {
    return pictureLicenseRequiresSourceUrl(field.license().value()) && field.sourceUrl().value().trim() === '';
  }

  protected chooseLicense(upload: InboxPicture): void {
    const field = this.licenseForms.get(upload.picture.id);
    if (!field || this.batchForm().submitting() || this.rowLicenseNeedsSource(field)) return;
    void submit(field, async () => {
      const license = numericEnumValue(
        PictureLicense,
        Number(field.license().value()),
        PictureLicense.PICTURE_LICENSE_UNKNOWN,
      );
      const sourceUrl = field.sourceUrl().value();
      try {
        await firstValueFrom(this.#updateLicense$(upload.picture.id, license, sourceUrl));
        upload.picture.license = license;
        upload.picture.sourceUrl = sourceUrl;
        if (this.editingLicense() === upload.picture.id) this.editingLicense.set(null);
        this.#cdr.markForCheck();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }

  protected batchLicenseNeedsSource(): boolean {
    return (
      this.licenseNeedsSource(this.batchLicense(), this.batchSourceUrl()) &&
      this.pictures().some((upload) => !upload.picture.sourceUrl.trim())
    );
  }

  protected applyLicenseToAll(): void {
    const license = this.batchLicense();
    const sourceUrl = this.batchSourceUrl().trim() || undefined;
    if (this.batchLicenseNeedsSource() || [...this.licenseForms.values()].some((field) => field().submitting())) return;
    void submit(this.batchForm, async () => {
      await Promise.all(
        this.pictures().map(async (upload) => {
          try {
            await firstValueFrom(this.#updateLicense$(upload.picture.id, license, sourceUrl));
            upload.picture.license = license;
            if (sourceUrl !== undefined) upload.picture.sourceUrl = sourceUrl;
            this.licenseForms
              .get(upload.picture.id)?.()
              .value.set({license: String(license), sourceUrl: upload.picture.sourceUrl});
            this.#cdr.markForCheck();
          } catch (error: unknown) {
            this.#toastService.handleError(error);
          }
        }),
      );
    });
  }

  protected toggleEditLicense(pictureId: string): void {
    this.editingLicense.update((current) => (current === pictureId ? null : pictureId));
  }

  protected crop(upload: InboxPicture): void {
    const modalRef = this.#modalService.open(UploadCrop, {centered: true, size: 'lg'});
    const componentRef = getModalComponentRef<UploadCrop>(modalRef);
    componentRef.setInput('picture', upload.picture);

    componentRef.instance.changed.subscribe((crop) => {
      this.#picturesClient
        .updatePicture(
          new UpdatePictureRequest({
            picture: new Picture({
              crop,
              id: upload.picture.id,
            }),
            updateMask: new FieldMask({paths: ['crop']}),
          }),
        )
        .pipe(
          tap(() => {
            const image = upload.picture.image;
            if (image) {
              const fullImage =
                crop.left === 0 && crop.top === 0 && crop.width >= image.width && crop.height >= image.height;
              image.cropLeft = fullImage ? 0 : crop.left;
              image.cropTop = fullImage ? 0 : crop.top;
              image.cropWidth = fullImage ? 0 : crop.width;
              image.cropHeight = fullImage ? 0 : crop.height;
              upload.cropTitle = inboxCropTitle(image);
              this.#cdr.markForCheck();
            }
          }),
          switchMap(() =>
            this.#picturesClient.getPicture(
              new PicturesRequest({
                fields: new PictureFields({image: true, thumbMedium: true}),
                language: this.#languageService.language,
                options: new PictureListOptions({id: upload.picture.id}),
              }),
            ),
          ),
          catchError((response: unknown) => {
            this.#toastService.handleError(response);
            return EMPTY;
          }),
          tap((response: Picture) => {
            // Reassign the whole object rather than mutating .image/.thumbMedium in place: the
            // OnPush <app-thumbnail> only re-renders when its `picture` input reference changes.
            upload.picture = new Picture({
              ...upload.picture.toObject(),
              image: response.image?.toObject(),
              thumbMedium: response.thumbMedium?.toObject(),
            });
            upload.cropTitle = inboxCropTitle(response.image);
            this.#cdr.markForCheck();
          }),
        )
        .subscribe();
    });
  }
}
