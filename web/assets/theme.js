// The saved light or dark theme, applied before the page paints. A file, not an inline script,
// so the Content-Security-Policy can allow scripts from this server only.
try{var t=localStorage.getItem('cardo-theme');if(t==='dark'||t==='light')document.documentElement.dataset.theme=t;}catch(e){}
