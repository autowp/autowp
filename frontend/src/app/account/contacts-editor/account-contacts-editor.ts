import type {User, UserContact} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpErrorResponse} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, effect, inject, input, signal} from '@angular/core';
import {disabled, form, FormField, submit} from '@angular/forms/signals';
import {UserContactPlatform} from '@grpc/spec.pb';
import {detectContact, parseContact, SOCIAL_PLATFORMS, socialPlatform} from '@services/user-contact';
import {UsersApi} from '@services/users-api';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {jsonFieldViolations} from '@utils/json-field-violations';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {firstValueFrom} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';

type ContactError = 'bad-format' | 'not-a-profile' | 'wrong-platform';

@Component({
  selector: 'app-account-contacts-editor',
  imports: [FormField, InvalidParamsPipe],
  templateUrl: './account-contacts-editor.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountContactsEditor {
  readonly #usersApi = inject(UsersApi);
  readonly #toastService = inject(ToastsService);

  readonly user = input.required<User.AsProtobufJSON>();

  protected readonly platforms = SOCIAL_PLATFORMS;
  protected readonly UNSPECIFIED = UserContactPlatform.USER_CONTACT_PLATFORM_UNSPECIFIED;

  protected readonly invalidParams = signal<InvalidParams>({});
  protected readonly rowErrors = signal<Record<number, string>>({});

  #revision = '0';
  #savedPublic = false;
  #savedContacts = '';

  readonly #model = signal({rows: [] as {platform: string; value: string}[], contactsPublic: false});
  protected readonly contactsForm = form(this.#model, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
  });

  constructor() {
    effect(() => {
      const user = this.user();
      this.#revision = user.contactsRevision;
      this.#savedPublic = user.contactsPublic;
      const contacts = user.contacts ?? [];
      this.#savedContacts = this.signature(contacts);
      this.#model.set({
        rows: contacts.map((contact) => ({
          platform: String(socialPlatform(contact.platform)?.id ?? this.UNSPECIFIED),
          value: contact.username,
        })),
        contactsPublic: user.contactsPublic,
      });
      this.rowErrors.set({});
      this.invalidParams.set({});
    });
  }

  private signature(contacts: UserContact.AsProtobufJSON[]) {
    return JSON.stringify(
      contacts.map(({platform, username}) => [platform, username] as const).sort(([a], [b]) => a.localeCompare(b)),
    );
  }

  protected addRow(): void {
    if (this.contactsForm().submitting()) return;
    this.#model.update((model) => ({...model, rows: [...model.rows, {platform: String(this.UNSPECIFIED), value: ''}]}));
  }

  protected removeRow(index: number): void {
    if (this.contactsForm().submitting()) return;
    this.#model.update((model) => ({...model, rows: model.rows.filter((_, i) => i !== index)}));
    this.validateAll();
  }

  protected onValueInput(index: number): void {
    const row = this.contactsForm.rows[index];
    if (!row) return;
    const detected = detectContact(row.value().value());
    if (detected) {
      row.platform().value.set(String(detected.platform));
      row.value().value.set(detected.username);
    }
    this.validateAll();
  }

  protected validateAll() {
    this.invalidParams.set({});
    const errors: Record<number, string> = {};
    const seen = new Set<UserContactPlatform>();
    const contacts: UserContact.AsProtobufJSON[] = [];
    const indices: number[] = [];
    for (const [index, row] of this.#model().rows.entries()) {
      if (!row.value.trim()) continue;
      const platform = numericEnumValue(UserContactPlatform, Number(row.platform), this.UNSPECIFIED);
      if (platform === this.UNSPECIFIED) {
        errors[index] = $localize`Select a social network`;
        continue;
      }
      if (seen.has(platform)) {
        errors[index] = $localize`:@@contact-duplicate:This social network is already listed`;
        continue;
      }
      const result = parseContact(platform, row.value);
      if ('error' in result) {
        errors[index] = this.errorText(result.error);
        continue;
      }
      seen.add(platform);
      indices.push(index);
      contacts.push({platform: UserContactPlatform[platform], username: result.username});
    }
    this.rowErrors.set(errors);
    return {contacts, indices};
  }

  protected save(): void {
    if (this.contactsForm().submitting()) return;
    const {contacts, indices} = this.validateAll();
    if (Object.keys(this.rowErrors()).length) return;

    const user = this.user();
    const contactsPublic = this.#model().contactsPublic;
    const paths: string[] = [];
    const signature = this.signature(contacts);
    if (signature !== this.#savedContacts) paths.push('contacts');
    if (contactsPublic !== this.#savedPublic) paths.push('contacts_public');
    if (!paths.length) return;
    void submit(this.contactsForm, async () => {
      try {
        await firstValueFrom(
          this.#usersApi.update(
            user.id,
            {
              ...(paths.includes('contacts') && {contacts}),
              ...(paths.includes('contacts_public') && {contactsPublic}),
            },
            this.#revision,
          ),
        );
        if (this.user() !== user) return;
        this.#revision = String(BigInt(this.#revision) + 1n);
        this.#savedPublic = contactsPublic;
        this.#savedContacts = signature;
        this.#toastService.success($localize`Data saved`);
      } catch (error: unknown) {
        if (this.user() !== user) return;
        this.showErrors(error, indices);
      }
    });
  }

  private errorText(error: ContactError): string {
    switch (error) {
      case 'not-a-profile':
        return $localize`This link is not a profile page`;
      case 'wrong-platform':
        return $localize`This link belongs to a different social network`;
      default:
        return $localize`This does not look like a valid username or profile link`;
    }
  }

  private showErrors(error: unknown, indices: number[]) {
    const violations =
      error instanceof HttpErrorResponse
        ? Object.entries(jsonFieldViolations(error.error)).flatMap(([field, entries]) =>
            Object.keys(entries).map((description) => ({field, description})),
          )
        : [];
    const errors: InvalidParams = {};
    for (const violation of violations) {
      const match = /^contacts\[(\d+)\]$/u.exec(violation.field);
      const index = match ? indices[Number(match[1])] : undefined;
      if (index !== undefined) errors[`contacts[${index}]`] = {message: violation.description};
    }
    this.invalidParams.set(errors);
    if (!violations.length || Object.keys(errors).length !== violations.length) this.#toastService.handleError(error);
  }
}
