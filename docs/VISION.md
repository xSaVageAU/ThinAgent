# Vision

## What it is

A minimal, hackable Windows desktop AI agent, private-first, built as a daily driver.

It works out of the box: chats, projects, agents, a model provider, tools. And every one of those is a
default, not a decision. Whatever the app does one way, a plugin can make it do another way, up to the
point where someone has built their own agent out of it.

## Why it exists

CLI agents (OpenCode, OhMyPi, and others) are good fallbacks when hitting limits on commercial
tools, but a CLI limits the UX. Most desktop AI apps are either too niche or too heavy and locked
down. This is a clean desktop workspace with the real power under the hood, where any part can be
replaced.

## The goal: a modular core

Three things should be true:

1. **There is never a "core doesn't let you do that".** If a part of core says "x is done like y", a
   plugin can say "do it like z". This is a rule about the code: anything core does or shows goes through
   a named operation, region, view, or action that a plugin can wrap or replace.
2. **The core is light and holds its opinions loosely.** It has defaults, because an app without any is
   not usable. It does not have defaults that cannot be changed.
3. **Plugins build on each other, not only on core.** A plugin can offer interfaces to other
   plugins, so a new mode can reuse an existing engine, and a new engine can reuse existing tools,
   memory, and providers.

The one limit: a plugin cannot take away the user's way to turn it off. What runs plugins stays core's.

## Core, core plugins, third-party plugins

- **Core** runs chats, projects, agents, and plugins, and draws the window.
- **Core plugins** are the parts of the default product: the agent engine, the model provider, tools,
  memory, panels. They ship inside the app and are changed with it. The user meets them as features, in
  Settings by topic, not as plugins to manage.
- **Third-party plugins** are what someone adds: the user, an agent, anyone. They have a page of their
  own that says, in plain words, what each one changes.

Core plugins are built from the same manifest and protocol as third-party ones. That keeps the split
honest: what a core plugin can do, a third-party plugin can do, and it can also replace the core
plugin.

### Where something belongs

- **Core** if everything else needs it to exist at all: the plugin host, sessions and runs as the
  shared record, the window, secrets, the parts registry.
- **A core plugin** if it is part of the product but someone could want a different one, or none.
- **A third-party plugin** (or an example) if it is not something every user of the default product
  should have.

Wherever it goes, it must be replaceable.

### Interfaces

- An interface is a named contract: a service, a hook pipeline, or an event.
- Every interface has an **owner**: core defines those of the default product, and a plugin defines
  the ones it offers to others.
- A plugin declares what it defines, what it provides, and what it needs, so the app can show how
  plugins fit together and what is missing.
- Shared *code* is a library compiled into plugins. A runtime interface is for *behaviour* that
  should be swappable.

## Strategy: derivative-driven

Do not design a plugin platform in the abstract. Build the real thing, a daily-driver coding
agent, as plugins, and let each interface be pulled into existence by a plugin that needs it.

- An interface with one implementation is a guess. A second implementation (a second provider, a
  second agent loop, a mode that drives a loop) is the test.
- If this becomes a public release, the daily driver lifts out as its own bundle of plugins.

## Principles

1. **Everything is replaceable.** See the goal. A new feature is not done until a plugin can change it.
2. **Good defaults.** The app is complete without a single third-party plugin.
3. **Agents are configuration.** Making one takes a form or a few lines of JSON, not code.
4. **Live-modifiable.** Enable, disable, edit, and hot-reload plugins without restarting.
5. **Language-agnostic by protocol.** Third-party backends are separate processes speaking JSON-RPC over
   stdio.
6. **Self-extending.** The agent can write and repair user plugins.
7. **Grounded work only.** A feature or task needs a real need behind it: something missing in
   daily use, or something this document requires.

## Non-goals (for now)

- Mobile or web targets; any OS other than Windows.
- Hosted services, accounts, sync, or a plugin marketplace.
- Sandboxing or capability enforcement. Plugins are trusted code.
- Plugin SDKs for languages other than Go.
