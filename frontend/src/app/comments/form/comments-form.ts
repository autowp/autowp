import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpErrorResponse} from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import {form, FormField, submit, validate} from '@angular/forms/signals';
import {CommentsType} from '@grpc/spec.pb';
import {AuthService} from '@services/auth-service';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {jsonFieldViolations} from '@utils/json-field-violations';
import {CommentsApi} from 'app/comments/comments-api';
import {firstValueFrom} from 'rxjs';

import {errorMessage} from '../../api-error';
import {ToastsService} from '../../toasts/toasts.service';
import {submissionKey} from '../submission';
import {validateComment} from '../validate-comment';

@Component({
  selector: 'app-comments-form',
  imports: [FormField, InvalidParamsPipe],
  templateUrl: './comments-form.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CommentsForm {
  readonly #destroyRef = inject(DestroyRef);
  readonly #auth = inject(AuthService);
  readonly #comments = inject(CommentsApi);
  readonly #toastService = inject(ToastsService);

  readonly #owner = computed(() => ({
    account: this.#auth.account(),
    itemId: this.itemID(),
    typeId: this.typeID(),
    parentId: this.parentID(),
  }));
  #key = submissionKey();
  readonly parentID = input<string>();
  readonly itemID = input.required<string>();
  readonly typeID = input.required<CommentsType>();
  readonly sent = output<{id: string; resolve: boolean}>();
  readonly canceled = output<null | string>();

  readonly resolve = input<boolean>(false);

  protected readonly invalidParams = signal<InvalidParams>({});

  readonly #model = signal({
    message: '',
    moderator_attention: false,
  });
  protected readonly form = form(this.#model, (path) => {
    validate(path.message, ({value}) => validateComment(value()));
  });

  constructor() {
    effect(() => {
      this.#owner();
      untracked(() => {
        this.#key = submissionKey();
        this.form().reset({message: '', moderator_attention: false});
        this.invalidParams.set({});
      });
    });
    effect(() => {
      this.#owner();
      const resolve = this.resolve();
      untracked(() => {
        if (this.form().submitting()) return;
        const field = this.form.message();
        const fixed = $localize`Fixed`;
        if (resolve && !field.value()) field.value.set(fixed);
        if (!resolve && !field.dirty() && field.value() === fixed) field.value.set('');
      });
    });
  }

  protected sendMessage() {
    const owner = this.#owner();
    if (!owner.account) return;
    void submit(this.form, async () => {
      this.invalidParams.set({});

      try {
        const payload = {
          itemId: owner.itemId,
          typeId: owner.typeId,
          parentId: owner.parentId,
          resolve: this.resolve(),
          message: this.#model().message.trim(),
          moderatorAttention: this.#model().moderator_attention,
        };
        const response = await firstValueFrom(
          this.#comments.add({
            ...payload,
            typeId: CommentsType[owner.typeId],
            parentId: owner.parentId ?? '0',
            requestId: this.#key(payload),
          }),
        );
        if (this.#destroyRef.destroyed || owner !== this.#owner()) return;
        this.#key = submissionKey();
        this.form().reset({message: '', moderator_attention: false});

        this.sent.emit({id: response.id, resolve: payload.resolve});
      } catch (error: unknown) {
        if (this.#destroyRef.destroyed || owner !== this.#owner()) return;
        const violations = error instanceof HttpErrorResponse ? jsonFieldViolations(error.error) : {};
        this.invalidParams.set(violations);
        if (!Object.keys(violations).length) this.#toastService.error(errorMessage(error));
      }
    });
  }

  protected cancel() {
    this.canceled.emit(null);
  }
}
