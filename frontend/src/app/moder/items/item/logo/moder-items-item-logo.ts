import type {Item} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpClient, HttpErrorResponse, HttpEventType} from '@angular/common/http';
import {ChangeDetectionStrategy, ChangeDetectorRef, Component, inject, input, output} from '@angular/core';
import {NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {ToastsService} from 'app/toasts/toasts.service';
import {RemarkModule} from 'ngx-remark';
@Component({
  selector: 'app-moder-items-item-logo',
  imports: [NgbProgressbar, InvalidParamsPipe, RemarkModule],
  templateUrl: './moder-items-item-logo.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemLogo {
  readonly #auth = inject(AuthService);
  readonly #toastService = inject(ToastsService);
  readonly #http = inject(HttpClient);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly item = input.required<Item>();

  readonly itemUpdated = output();

  protected readonly canLogo = this.#auth.hasRole(Role.BRANDS_MODER);
  protected progress: null | {
    failed: boolean;
    filename: string;
    invalidParams: InvalidParams;
    percentage: number;
    success: boolean;
  } = null;

  protected get uploading(): boolean {
    return !!this.progress && !this.progress.failed && !this.progress.success;
  }

  protected onChange(event: Event) {
    if (this.uploading) return;
    const input = event.target as HTMLInputElement;
    const file = input.files?.item(0);
    if (!file) return;

    input.value = '';
    const progress = {
      failed: false,
      filename: file.name,
      invalidParams: {},
      percentage: 0,
      success: false,
    };

    this.progress = progress;
    const formData: FormData = new FormData();
    formData.append('file', file);

    this.#cdr.markForCheck();

    this.#http
      .request('POST', '/api/item/' + this.item().id + '/logo', {
        body: formData,
        observe: 'events',
        reportDownloadProgress: true,
      })
      .subscribe({
        error: (error: unknown) => {
          progress.failed = true;
          progress.percentage = 100;
          const body =
            error instanceof HttpErrorResponse ? (error.error as null | {invalid_params?: InvalidParams}) : null;
          progress.invalidParams = body?.invalid_params ?? {};
          if (!body?.invalid_params?.['file']) this.#toastService.handleError(error);
          this.#cdr.markForCheck();
        },
        next: (event) => {
          if (event.type === HttpEventType.DownloadProgress && event.total) {
            progress.percentage = Math.round(50 + 25 * (event.loaded / event.total));
            this.#cdr.markForCheck();
          } else if (event.type === HttpEventType.Response) {
            progress.percentage = 100;
            progress.success = true;
            this.#cdr.markForCheck();
            this.itemUpdated.emit();
          }
        },
      });
  }
}
