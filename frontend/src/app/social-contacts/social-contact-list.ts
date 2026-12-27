import type {UserContact} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {socialContactUrl, socialPlatform} from '@services/user-contact';

interface RenderedContact {
  bi: string | undefined;
  name: string;
  svg: string | undefined;
  url: string;
}

@Component({
  selector: 'app-social-contact-list',
  imports: [NgbTooltip],
  templateUrl: './social-contact-list.html',
  styleUrl: './social-contact-list.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SocialContactList {
  readonly contacts = input<UserContact.AsProtobufJSON[]>([]);

  protected readonly rendered = computed<RenderedContact[]>(() =>
    this.contacts()
      .map((contact): null | RenderedContact => {
        const platform = socialPlatform(contact.platform);
        if (!platform) {
          return null;
        }
        return {
          name: platform.name,
          url: socialContactUrl(platform.id, contact.username),
          bi: platform.bi,
          svg: platform.svg,
        };
      })
      .filter((item): item is RenderedContact => item !== null),
  );
}
