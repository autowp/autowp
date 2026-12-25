import type {OnInit} from '@angular/core';
import type {PersonSearchSelection} from '@utils/person-search/person-search';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {disabled, form, FormField} from '@angular/forms/signals';
import {
  CreatePictureItemRequest,
  Picture,
  PictureFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PictureLicense,
  PictureListOptions,
  PicturesRequest,
  SetPictureItemItemIDRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {NgbActiveModal, NgbModal, NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {pictureLicenseOptions} from '@utils/license-badge/license-badge';
import {LicenseHelpModal} from '@utils/license-help-modal/license-help-modal';
import {maxCodePoints} from '@utils/max-code-points';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {PersonSearch} from '@utils/person-search/person-search';
import {getPictureLicenseTranslation, pictureLicenseRequiresSourceUrl} from '@utils/translations';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, EMPTY, from, map, mergeMap, of, switchMap, tap, toArray} from 'rxjs';

import {BULK_MODERATION_CONCURRENCY} from '../bulk-moderation';

interface PictureSummary {
  authorId: string | undefined;
  id: string;
  license: PictureLicense;
  sourceUrl: string;
}

@Component({
  selector: 'app-moder-pictures-bulk-edit-modal',
  imports: [FormField, PersonSearch, NgbProgressbar],
  templateUrl: './moder-pictures-bulk-edit-modal.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesBulkEditModal implements OnInit {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);
  readonly #modalService = inject(NgbModal);

  readonly pictureIds = input.required<string[]>();

  readonly applied = output<string[]>();

  protected readonly PictureItemType = PictureItemType;

  protected readonly loading = signal(true);
  readonly saving = signal(false);
  protected readonly missing = signal<string[]>([]);
  protected readonly failed = signal<string[]>([]);
  protected readonly pictures = signal<PictureSummary[]>([]);

  protected readonly licenseOptions: {label: string; value: PictureLicense}[] = pictureLicenseOptions.map((value) => ({
    label: getPictureLicenseTranslation(value.toString()),
    value,
  }));

  // Empty licence/URL and a null author mean "leave as is".
  readonly #editModel = signal({license: '', sourceUrl: ''});
  protected readonly editForm = form(this.#editModel, (path) => {
    maxCodePoints(path.sourceUrl, 500);
    disabled(path, {when: () => this.saving()});
  });
  protected readonly licenseChoice = computed(() =>
    this.#editModel().license === ''
      ? null
      : numericEnumValue(PictureLicense, Number(this.#editModel().license), PictureLicense.PICTURE_LICENSE_UNKNOWN),
  );
  protected readonly sourceUrlChoice = computed(() => this.#editModel().sourceUrl);
  protected readonly authorChoice = signal<null | PersonSearchSelection>(null);

  // Counts of already-selected photos whose current value differs from what is about to be
  // written, so the template can show "you are about to overwrite N photos" next to each field.
  protected readonly licenseWarningCount = computed(() => {
    const choice = this.licenseChoice();
    if (choice === null) {
      return 0;
    }
    return this.pictures().filter(
      (picture) => picture.license !== PictureLicense.PICTURE_LICENSE_UNKNOWN && picture.license !== choice,
    ).length;
  });

  protected readonly sourceUrlWarningCount = computed(() => {
    const choice = this.sourceUrlChoice().trim();
    if (choice === '') {
      return 0;
    }
    return this.pictures().filter((picture) => picture.sourceUrl !== '' && picture.sourceUrl !== choice).length;
  });

  protected readonly authorWarningCount = computed(() => {
    const choice = this.authorChoice();
    if (!choice) {
      return 0;
    }
    return this.pictures().filter((picture) => picture.authorId !== undefined && picture.authorId !== choice.id).length;
  });

  // A CC/PD licence claim requires a source URL (see pictureLicenseRequiresSourceUrl). Counts
  // photos that would end up with neither the typed URL nor one of their own.
  protected readonly licenseNeedsSourceCount = computed(() => {
    const choice = this.licenseChoice();
    if (choice === null || !pictureLicenseRequiresSourceUrl(choice.toString())) {
      return 0;
    }
    const typed = this.sourceUrlChoice().trim();
    return typed === '' ? this.pictures().filter((picture) => picture.sourceUrl === '').length : 0;
  });

  protected readonly canApply = computed(
    () =>
      !this.loading() &&
      !this.saving() &&
      this.missing().length === 0 &&
      this.pictures().length > 0 &&
      !this.editForm().invalid() &&
      !this.licenseNeedsSourceCount() &&
      (this.licenseChoice() !== null || !!this.sourceUrlChoice().trim() || !!this.authorChoice()),
  );

  ngOnInit(): void {
    this.#picturesClient
      .getPictures(
        new PicturesRequest({
          fields: new PictureFields({
            pictureItem: new PictureItemsRequest({
              options: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_AUTHOR}),
            }),
          }),
          language: this.#languageService.language,
          limit: this.pictureIds().length,
          options: new PictureListOptions({ids: this.pictureIds()}),
        }),
      )
      .pipe(
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          this.activeModal.dismiss();
          return EMPTY;
        }),
      )
      .subscribe((response) => {
        const summaries: PictureSummary[] = (response.items ?? []).map((picture) => {
          const authorItem = (picture.pictureItems?.items ?? []).at(0);
          return {
            authorId: authorItem?.itemId,
            id: picture.id,
            license: picture.license,
            sourceUrl: picture.sourceUrl,
          };
        });

        const found = new Set(summaries.map((picture) => picture.id));
        this.missing.set(this.pictureIds().filter((id) => !found.has(id)));
        this.pictures.set(summaries);
        this.loading.set(false);
      });
  }

  protected onAuthorSelected(selection: PersonSearchSelection): void {
    this.authorChoice.set(selection);
  }

  protected clearAuthorChoice(): void {
    this.authorChoice.set(null);
  }

  protected showLicenseHelp(): void {
    this.#modalService.open(LicenseHelpModal, {centered: true, size: 'lg'});
  }

  protected apply(): void {
    if (!this.canApply()) return;
    this.saving.set(true);
    const license = this.licenseChoice();
    const sourceUrl = this.sourceUrlChoice().trim();
    const author = this.authorChoice();
    from(this.pictures())
      .pipe(
        mergeMap(
          (picture) =>
            this.#applyToPicture$(picture, license, sourceUrl, author).pipe(
              map(() => picture.id),
              catchError((error: unknown) => {
                this.#toastService.handleError(error);
                return EMPTY;
              }),
            ),
          BULK_MODERATION_CONCURRENCY,
        ),
        toArray(),
      )
      .subscribe((completed) => {
        const done = new Set(completed);
        const remaining = this.pictures().filter((picture) => !done.has(picture.id));
        this.pictures.set(remaining);
        this.failed.set(remaining.map((picture) => picture.id));
        this.saving.set(false);
        // A metadata update can succeed even when replacing the author fails.
        this.applied.emit(completed);
        if (!remaining.length) this.activeModal.close();
      });
  }

  #applyToPicture$(
    picture: PictureSummary,
    license: null | PictureLicense,
    sourceUrl: string,
    author: null | PersonSearchSelection,
  ): Observable<unknown> {
    const paths: string[] = [];
    const patch = new Picture({id: picture.id});

    if (license !== null && license !== picture.license) {
      paths.push('license');
      patch.license = license;
    }
    if (sourceUrl !== '' && sourceUrl !== picture.sourceUrl) {
      paths.push('source_url');
      patch.sourceUrl = sourceUrl;
    }

    const update$: Observable<unknown> =
      paths.length > 0
        ? this.#picturesClient
            .updatePicture(new UpdatePictureRequest({picture: patch, updateMask: new FieldMask({paths})}))
            .pipe(
              tap(() => {
                if (license !== null) picture.license = license;
                if (sourceUrl !== '') picture.sourceUrl = sourceUrl;
              }),
            )
        : of(null);

    if (!author || picture.authorId === author.id) {
      return update$;
    }

    const previous = picture.authorId;
    const type = PictureItemType.PICTURE_ITEM_AUTHOR;
    return update$.pipe(
      switchMap(() =>
        previous
          ? this.#picturesClient.setPictureItemItemID(
              new SetPictureItemItemIDRequest({
                pictureId: picture.id,
                itemId: previous,
                newItemId: author.id,
                type,
              }),
            )
          : this.#picturesClient.createPictureItem(
              new CreatePictureItemRequest({
                pictureId: picture.id,
                itemId: author.id,
                type,
              }),
            ),
      ),
    );
  }
}
