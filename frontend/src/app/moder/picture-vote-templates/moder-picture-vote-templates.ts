import type {OnInit} from '@angular/core';
import type {ModerVoteTemplate} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {form, FormField, required, submit, validate} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {validateVoteReason} from '@services/picture-moder-vote';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {ToastsService} from 'app/toasts/toasts.service';
import {firstValueFrom} from 'rxjs';

import {APIPictureModerVoteTemplateService} from '../../api/picture-moder-vote-template/picture-moder-vote-template.service';
@Component({
  selector: 'app-moder-picture-vote-templates',
  imports: [ResourceStatus, RouterLink, FormField],
  templateUrl: './moder-picture-vote-templates.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPictureVoteTemplates implements OnInit {
  readonly #voteTemplateService = inject(APIPictureModerVoteTemplateService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);

  protected readonly templatesResource = this.#voteTemplateService.getTemplatesResource();
  protected readonly templates = computed(() =>
    this.templatesResource.hasValue() ? this.templatesResource.value() : undefined,
  );
  readonly #model = signal({vote: '-1', name: ''});
  protected readonly form = form(this.#model, (path) => {
    validate(path.name, ({value}) => validateVoteReason(value()));
    required(path.vote);
  });

  protected readonly deleting = signal(false);

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURE_VOTE_TEMPLATES,
    });
  }

  protected async deleteTemplate(template: ModerVoteTemplate.AsProtobufJSON) {
    if (this.deleting() || this.form().submitting()) return;
    this.deleting.set(true);
    try {
      await firstValueFrom(this.#voteTemplateService.deleteTemplate$(template.id));
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.deleting.set(false);
    }
  }

  protected createTemplate() {
    if (this.deleting() || this.form().submitting()) return;
    void submit(this.form, async () => {
      try {
        const model = this.#model();
        await firstValueFrom(
          this.#voteTemplateService.createTemplate$({
            name: model.name,
            vote: Number(model.vote),
          }),
        );
        if (this.#model() === model) this.form().reset({...model, name: ''});
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }
}
