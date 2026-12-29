import angular from 'angular-eslint';
import {Linter} from 'eslint';
import assert from 'node:assert/strict';
import path from 'node:path';
import {test} from 'node:test';
import tseslint from 'typescript-eslint';

import angularStyle from './angular-style.mjs';

const linter = new Linter();
function lint(code, filename = 'user-profile.ts') {
  return linter.verify(
    code,
    [
      {
        files: ['**/*.ts'],
        languageOptions: {parser: tseslint.parser},
        plugins: {'local-angular': angularStyle},
        rules: {
          'local-angular/component-names': 'error',
          'local-angular/member-order': 'error',
          'local-angular/resource-auth-id': 'error',
        },
      },
    ],
    {filename: path.resolve('src/app', filename)},
  );
}

const component = (name, metadata = '{}') =>
  `import {Component} from '@angular/core'; @Component(${metadata}) export class ${name} {}`;

test('accepts matching component names and additional descriptive styles', () => {
  assert.deepEqual(
    lint(
      component(
        'UserProfile',
        "{templateUrl: './user-profile.html', styleUrls: ['./user-profile.scss', './user-profile-settings.scss']}",
      ),
    ),
    [],
  );
});

test('rejects the legacy suffix even if the filename matches the class', () => {
  assert.deepEqual(
    lint(component('UserProfileComponent'), 'user-profile-component.ts').map((m) => m.messageId),
    ['suffix'],
  );
});

test('rejects a mismatched filename', () => {
  assert.deepEqual(
    lint(component('UserProfile'), 'profile.ts').map((m) => m.messageId),
    ['filename'],
  );
});

test('rejects generic and non-colocated resource names', () => {
  assert.deepEqual(
    lint(
      component('UserProfile', "{templateUrl: './profile.html', styleUrls: ['./styles.scss', '../user-profile.scss']}"),
    ).map((m) => m.messageId),
    ['resource', 'resource', 'resource'],
  );
});

test('recognizes Angular aliases and ignores unrelated decorators', () => {
  assert.deepEqual(lint("import {Component as View} from '@angular/core'; @View({}) class UserProfile {}"), []);
  assert.deepEqual(lint("import * as ng from '@angular/core'; @ng.Component({}) class UserProfile {}"), []);
  assert.deepEqual(lint("import {Component} from 'another-library'; @Component({}) class LegacyComponent {}"), []);
});

test('allows private, public and protected fields in their initialization order', () => {
  assert.deepEqual(
    lint(
      'class Example { private first = 1; public second = this.first; protected third = this.second; constructor() {} protected run() {} private stop() {} }',
    ),
    [],
  );
});

test('rejects fields below methods without offering an unsafe automatic reorder', () => {
  const messages = lint('class Example { run() {} protected value = 1; }');
  assert.equal(messages.length, 1);
  assert.equal(messages[0].ruleId, 'local-angular/member-order');
  assert.equal(messages[0].fix, undefined);
});

test('keeps arrow-function properties with fields without sorting their initializers', () => {
  assert.deepEqual(
    lint(
      'class Example { private callback = () => this.value; protected value = 1; public handler = this.callback; constructor() {} run() {} }',
    ),
    [],
  );
});

test('requires constructors before methods, but leaves interfaces alone', () => {
  assert.deepEqual(
    lint('class Example { run() {} constructor() {} }').map((m) => m.messageId),
    ['order'],
  );
  assert.deepEqual(lint('interface Example { run(): void; value: number; }'), []);
});

test('require-disable-reason checks line and block directives using ESLint justifications', () => {
  const verify = (code) =>
    linter.verify(code, {
      plugins: {'local-angular': angularStyle},
      rules: {'local-angular/require-disable-reason': 'error', 'no-debugger': 'error'},
    });
  for (const code of [
    '// eslint-disable-next-line no-debugger\ndebugger;',
    'debugger; // eslint-disable-line no-debugger',
    '/* eslint-disable no-debugger */ debugger; /* eslint-enable no-debugger */',
  ]) {
    assert.deepEqual(
      verify(code).map((problem) => problem.messageId),
      ['missing'],
    );
  }
  assert.deepEqual(
    verify('/* eslint-disable no-debugger -- Fixture. */ debugger; /* eslint-enable no-debugger */'),
    [],
  );
  assert.deepEqual(verify('// eslint-disable-next-line no-debugger -- Fixture.\ndebugger;'), []);
});

test('require-disable-reason also checks Angular template comments', () => {
  const messages = linter.verify('<!-- eslint-disable-next-line no-debugger -->\n<div></div>', {
    languageOptions: {parser: angular.templateParser},
    plugins: {'local-angular': angularStyle},
    rules: {'local-angular/require-disable-reason': 'error'},
  });
  assert.ok(messages.some((message) => message.messageId === 'missing'));
});

const resourceImport = "import {rxResource} from '@angular/core/rxjs-interop';";

test('requires every auth signal read by params in the SSR snapshot id', () => {
  const messages = lint(
    resourceImport +
      `
    class Page {
      #authenticated = signal(false);
      data = rxResource({
        params: () => {
          if (this.#authenticated() === undefined) return undefined;
          return {user: this.#authenticated(), moderator: this.isModer()};
        },
        id: 'authenticated-isModer',
        stream: () => EMPTY,
      });
    }`,
  );
  assert.deepEqual(
    messages.map((message) => message.messageId),
    ['missing', 'missing'],
  );
});

test('accepts auth-aware ids, client-only resources and calls shadowing the import', () => {
  assert.deepEqual(
    lint(
      resourceImport +
        [
          'rxResource({params: () => this.authenticated(), id: `page-${this.authenticated() ? "auth" : "anon"}`});',
          'rxResource({params: () => this.isModer()});',
          'rxResource({id: "static", params: () => ({authenticated: false})});',
          'function helper(rxResource) { rxResource({id: "local", params: () => isAuth()}); }',
        ].join('\n'),
    ),
    [],
  );
});

test('recognizes aliased and namespace imports and distinguishes role arguments', () => {
  const code = `
    import {rxResource as load} from '@angular/core/rxjs-interop';
    import * as interop from '@angular/core/rxjs-interop';
    load({id: 'user', params: () => isAuthenticated()});
    interop.rxResource({id: String(this.hasRole(Role.User)), params: () => this.hasRole(Role.Admin)});
  `;
  assert.deepEqual(
    lint(code).map((m) => m.messageId),
    ['missing', 'missing'],
  );
});

test('requires authentication for personalized gRPC fields even when params are absent', () => {
  const code =
    resourceImport +
    `
      import {PictureFields as Fields} from '@grpc/models';
      import * as pb from '@grpc/models';
      import {picturePageRequest} from 'app/picture/picture-page-support';
      rxResource({id:'comments',stream:()=> Fields.create({commentsCount:true})});
      rxResource({id:String(this.isModer()),params:()=>this.isModer(),stream:()=>Fields.create({votes:true})});
      rxResource({id:'item',params:()=>this.page(),stream:()=>pb.ItemFields.create({canEditSpecs:true})});
      rxResource({id:'picture',stream:()=>picturePageRequest('en',id)});
      rxResource({id:'fixed',params:()=>this.authenticated(),stream:()=>Fields.create({rights:true})});
    `;
  assert.deepEqual(
    lint(code).map((m) => m.messageId),
    ['personal', 'personal', 'personal', 'personal', 'missing'],
  );
});

test('allows public fields, local types, resources without transfer IDs and auth-aware snapshots', () => {
  const code =
    resourceImport +
    `
      import {PictureFields} from '@grpc/models';
      rxResource({id:'public',stream:()=>PictureFields.create({votes:false,moderVote:true,views:true})});
      rxResource({stream:()=>PictureFields.create({commentsCount:true})});
      rxResource({id:String(this.authenticated()),params:()=>this.authenticated(),stream:()=>PictureFields.create({subscribed:true})});
      function local(PictureFields){rxResource({id:'local',stream:()=>PictureFields.create({votes:true})})}
    `;
  assert.deepEqual(lint(code), []);
});
