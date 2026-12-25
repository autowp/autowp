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
  DestroyRef,
  inject,
  Injector,
  input,
  signal,
} from '@angular/core';
import {takeUntilDestroyed} from '@angular/core/rxjs-interop';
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
import {catchError, defer, EMPTY, finalize, firstValueFrom, mergeMap, of, Subject, tap} from 'rxjs';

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
  pictureIds: Set<string>;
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
  readonly #destroyRef = inject(DestroyRef);
  readonly #injector = inject(Injector);

  readonly batchIncomplete = input(false);
  readonly pictures = input.required<InboxPicture[]>();

  protected readonly PictureItemType = PictureItemType;

  protected readonly licenseOptions: {label: string; value: PictureLicense}[] = pictureLicenseOptions.map((value) => ({
    label: getPictureLicenseTranslation(value.toString()),
    value,
  }));

  protected readonly batchAuthor = signal<null | PersonSearchSelection>(null);
  protected readonly cascades = signal<CascadeState[]>([]);
  protected readonly cascadeStickyThreshold = cascadeStickyThreshold;
  protected readonly pendingAuthors = new Set<string>();
  readonly #authorJobs = new Subject<() => Observable<unknown>>();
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
  readonly #batchAuthorChoice = new Map<string, CascadeState>();
  #previousPictures: InboxPicture[] | undefined;
  #processedCount = 0;
  readonly #cropRefreshes = new WeakMap<InboxPicture, object>();

  constructor() {
    this.#authorJobs
      .pipe(
        mergeMap((run) => run(), 4),
        takeUntilDestroyed(),
      )
      .subscribe();
  }

  ngDoCheck(): void {
    let added = false;

    const pictures = this.pictures();
    if (pictures !== this.#previousPictures) {
      this.#previousPictures = pictures;
      this.#processedCount = 0;
      this.licenseForms.clear();
    }
    while (this.#processedCount < pictures.length) {
      const upload = pictures[this.#processedCount++];
      if (!upload) continue;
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
    return this.#picturesClient.createPictureItem(
      new CreatePictureItemRequest({
        itemId,
        pictureId,
        type: PictureItemType.PICTURE_ITEM_AUTHOR,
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

    this.#changeAuthor(upload, () => {
      if (this.#batchAuthorChoice.get(choice.key) !== choice) return EMPTY;
      return this.#linkAuthor$(upload.picture.id, choice.itemId).pipe(
        tap(() => {
          upload.author = {id: choice.itemId, nameHtml: choice.authorName};
          choice.pictureIds.add(upload.picture.id);
          this.cascades.update((states) => (states.includes(choice) ? [...states] : [...states, choice]));
        }),
      );
    });
  }

  #changeAuthor(upload: InboxPicture, change: () => Observable<unknown>): void {
    const id = upload.picture.id;
    if (this.pendingAuthors.has(id)) return;
    this.pendingAuthors.add(id);
    this.#authorJobs.next(() =>
      defer(change).pipe(
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          return EMPTY;
        }),
        finalize(() => {
          this.pendingAuthors.delete(id);
          this.#cdr.markForCheck();
        }),
      ),
    );
  }

  protected pickSuggestion(upload: InboxPicture, suggestion: PictureAuthorSuggestion): void {
    if (upload.author) return;
    const authorName = suggestion.item?.nameHtml ?? '';
    const itemId = suggestion.itemId;
    this.#changeAuthor(upload, () =>
      this.#linkAuthor$(upload.picture.id, itemId).pipe(
        tap(() => {
          upload.author = {id: itemId, nameHtml: authorName};
          const key = upload.suggestionKey;
          if (!key) return;
          this.#batchAuthorChoice.set(key, {key, authorName, itemId, pictureIds: new Set()});
          for (const other of this.pictures()) {
            if (other.suggestionKey === key) this.#applyBatchChoice(other);
          }
        }),
      ),
    );
  }

  protected chooseAuthor(upload: InboxPicture, selection: PersonSearchSelection): void {
    this.editingAuthor.set(null);
    const previous = upload.author;
    if (previous?.id === selection.id) return;
    this.#changeAuthor(upload, () =>
      (previous
        ? this.#picturesClient.setPictureItemItemID(
            new SetPictureItemItemIDRequest({
              pictureId: upload.picture.id,
              itemId: previous.id,
              newItemId: selection.id,
              type: PictureItemType.PICTURE_ITEM_AUTHOR,
            }),
          )
        : this.#linkAuthor$(upload.picture.id, selection.id)
      ).pipe(
        tap(() => {
          this.#forgetAssignment(upload.picture.id);
          upload.author = {id: selection.id, nameHtml: selection.nameHtml};
        }),
      ),
    );
  }

  #forgetAssignment(id: string): void {
    for (const state of this.cascades()) state.pictureIds.delete(id);
    this.cascades.update((states) => states.filter((state) => state.pictureIds.size > 0));
  }

  protected clearAuthor(upload: InboxPicture): void {
    const author = upload.author;
    if (!author) return;
    this.#changeAuthor(upload, () =>
      this.#unlinkAuthor$(upload.picture.id, author.id).pipe(
        tap(() => {
          upload.author = null;
          this.#forgetAssignment(upload.picture.id);
        }),
      ),
    );
  }

  protected applyAuthorToAll(): void {
    const choice = this.batchAuthor();
    if (!choice || this.batchIncomplete() || this.pendingAuthors.size) return;
    for (const upload of this.pictures()) {
      if (!upload.author) this.chooseAuthor(upload, choice);
    }
  }

  protected undoCascade(state: CascadeState): void {
    if (this.pendingAuthors.size) return;
    if (this.#batchAuthorChoice.get(state.key) === state) this.#batchAuthorChoice.delete(state.key);
    for (const upload of this.pictures()) {
      if (state.pictureIds.has(upload.picture.id) && upload.author?.id === state.itemId) this.clearAuthor(upload);
    }
  }

  protected dismissCascade(state: CascadeState): void {
    state.pictureIds.clear();
    this.cascades.update((states) => states.filter((other) => other !== state));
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

  #updateLicense$(picture: Picture, license: PictureLicense, sourceUrl?: string): Observable<unknown> {
    const paths: string[] = [];
    if (license !== picture.license) paths.push('license');
    if (sourceUrl !== undefined && sourceUrl !== picture.sourceUrl) paths.push('source_url');
    if (!paths.length) return of(undefined);
    return this.#picturesClient.updatePicture(
      new UpdatePictureRequest({
        picture: new Picture({id: picture.id, license, sourceUrl}),
        updateMask: new FieldMask({paths}),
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
        await firstValueFrom(this.#updateLicense$(upload.picture, license, sourceUrl));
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
    if (
      this.batchIncomplete() ||
      this.batchLicenseNeedsSource() ||
      [...this.licenseForms.values()].some((field) => field().submitting())
    )
      return;
    void submit(this.batchForm, async () => {
      for (const upload of [...this.pictures()]) {
        if (this.#destroyRef.destroyed) return;
        try {
          await firstValueFrom(this.#updateLicense$(upload.picture, license, sourceUrl));
          const field = this.licenseForms.get(upload.picture.id);
          const previousLicense = String(upload.picture.license);
          const previousSource = upload.picture.sourceUrl;
          upload.picture.license = license;
          if (sourceUrl !== undefined) upload.picture.sourceUrl = sourceUrl;
          if (field?.license().value() === previousLicense) field.license().value.set(String(license));
          if (field && sourceUrl !== undefined && field.sourceUrl().value() === previousSource) {
            field.sourceUrl().value.set(sourceUrl);
          }
          this.#cdr.markForCheck();
        } catch (error: unknown) {
          this.#toastService.handleError(error);
        }
      }
    });
  }

  protected toggleEditLicense(pictureId: string): void {
    this.editingLicense.update((current) => (current === pictureId ? null : pictureId));
  }

  protected crop(upload: InboxPicture): void {
    const modalRef = this.#modalService.open(UploadCrop, {
      centered: true,
      size: 'lg',
      beforeDismiss: (): boolean => !componentRef.instance.saving(),
    });
    const componentRef = getModalComponentRef<UploadCrop>(modalRef);
    componentRef.setInput('picture', upload.picture);
    const unregister = this.#destroyRef.onDestroy(() => {
      modalRef.close();
    });
    modalRef.hidden.subscribe(unregister);

    componentRef.instance.changed.subscribe((crop) => {
      const refresh = {};
      this.#cropRefreshes.set(upload, refresh);
      const image = upload.picture.image;
      if (image) {
        const fullImage = crop.left === 0 && crop.top === 0 && crop.width >= image.width && crop.height >= image.height;
        image.cropLeft = fullImage ? 0 : crop.left;
        image.cropTop = fullImage ? 0 : crop.top;
        image.cropWidth = fullImage ? 0 : crop.width;
        image.cropHeight = fullImage ? 0 : crop.height;
        upload.picture = new Picture({
          ...upload.picture.toObject(),
          cropped: !fullImage,
          cropResolution: fullImage ? '' : `${image.cropWidth}×${image.cropHeight}`,
        });
        upload.cropTitle = inboxCropTitle(image);
        this.#cdr.markForCheck();
      }
      this.#picturesClient
        .getPicture(
          new PicturesRequest({
            fields: new PictureFields({image: true, thumbMedium: true}),
            language: this.#languageService.language,
            options: new PictureListOptions({id: upload.picture.id}),
          }),
        )
        .pipe(
          catchError((response: unknown) => {
            if (this.#cropRefreshes.get(upload) === refresh) this.#toastService.handleError(response);
            return EMPTY;
          }),
          takeUntilDestroyed(this.#destroyRef),
          tap((response: Picture) => {
            if (this.#cropRefreshes.get(upload) !== refresh) return;
            // Reassign the whole object rather than mutating .image/.thumbMedium in place: the
            // OnPush <app-thumbnail> only re-renders when its `picture` input reference changes.
            upload.picture = new Picture({
              ...upload.picture.toObject(),
              cropped: response.cropped,
              cropResolution: response.cropResolution,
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
