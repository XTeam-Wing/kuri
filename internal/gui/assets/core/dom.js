import { esc } from './format.js';
import { ico } from './icons.js';

const $ = id => document.getElementById(id);
const modal = $('modal');
let timer;

function toast(msg) {
  clearTimeout(timer);
  $('toast').hidden = false;
  $('toast').textContent = msg;
  timer = setTimeout(() => ($('toast').hidden = true), 4200);
}

function render(id, html) {
  const target = $(id);
  if (target.__html === html) return;
  target.innerHTML = target.__html = html;
}

function setText(node, value) {
  if (node && node.textContent !== value) node.textContent = value;
}

function show(title, body, buttons = []) {
  modal.classList.remove('wide', 'artifactModal');
  $('modalHead').querySelector('h2').textContent = title;
  $('modalBody').innerHTML = body;
  $('modalFoot').replaceChildren();
  for (const [name, action, style = 'mini', icon] of buttons) {
    const button = document.createElement('button');
    button.className = style;
    button.innerHTML = (icon ? ico(icon) : '') + esc(name);
    button.onclick = async () => {
      try {
        await action();
      } catch (err) {
        feedback(err.message);
      }
    };
    $('modalFoot').append(button);
  }
  if (!modal.open) modal.showModal();
  $('modalBody').scrollTop = 0;
}

function feedback(text) {
  if (!modal.open) {
    toast(text);
    return;
  }
  let note = $('feedback');
  if (!note) {
    note = document.createElement('p');
    note.id = 'feedback';
    note.className = 'confirmtext';
    $('modalBody').append(note);
  }
  note.textContent = text;
  note.scrollIntoView({ block: 'nearest' });
}

function closeDialog() {
  modal.close();
}

export { $, closeDialog, feedback, modal, render, setText, show, toast };
