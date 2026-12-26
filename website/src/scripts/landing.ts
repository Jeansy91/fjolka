// The copy buttons on the landing page.
document.querySelectorAll<HTMLButtonElement>('button.copy').forEach((btn) => {
  btn.addEventListener('click', async () => {
    const code = btn.parentElement?.querySelector('code')?.textContent ?? ''
    try {
      await navigator.clipboard.writeText(code)
    } catch {
      const r = document.createRange()
      const node = btn.parentElement?.querySelector('code')
      if (node) {
        r.selectNodeContents(node)
        const s = getSelection()
        s?.removeAllRanges()
        s?.addRange(r)
        document.execCommand('copy')
        s?.removeAllRanges()
      }
    }
    btn.textContent = btn.dataset.copiedLabel ?? 'Copied'
    btn.classList.add('done')
    setTimeout(() => {
      btn.textContent = btn.dataset.copyLabel ?? 'Copy'
      btn.classList.remove('done')
    }, 1800)
  })
})
