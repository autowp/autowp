import type {CommentsType} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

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
import {AddCommentRequest} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {AuthService} from '@services/auth-service';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {firstValueFrom} from 'rxjs';

import {extractFieldViolations, fieldViolations2InvalidParams} from '../../grpc';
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
  readonly #comments = inject(CommentsClient);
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
          this.#comments.add(new AddCommentRequest({...payload, requestId: this.#key(payload)})),
        );
        if (this.#destroyRef.destroyed || owner !== this.#owner()) return;
        this.#key = submissionKey();
        this.form().reset({message: '', moderator_attention: false});

        this.sent.emit({id: response.id, resolve: payload.resolve});
      } catch (error: unknown) {
        if (this.#destroyRef.destroyed || owner !== this.#owner()) return;
        if (error instanceof GrpcStatusEvent) {
          const fieldViolations = extractFieldViolations(error);
          this.invalidParams.set(fieldViolations2InvalidParams(fieldViolations));
          if (fieldViolations.length === 0) {
            this.#toastService.handleError(error);
          }
        } else {
          this.#toastService.handleError(error);
        }
      }
    });
  }

  protected cancel() {
    this.canceled.emit(null);
  }
}
