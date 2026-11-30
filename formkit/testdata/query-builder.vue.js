export default function mount(ctx) {
  const button = ctx.document.createElement('button')
  button.textContent = 'Run'
  ctx.root.append(button)
}
