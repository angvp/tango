// Host script for the Stock fixture page. It is loaded with defer before
// Alpine's CSP build, so the component is registered when Alpine starts. The
// CSP build evaluates no code from markup: every expression in the page names
// a property or a method declared here.
document.addEventListener('alpine:init', function () {
  window.Alpine.data('stockFilter', function () {
    return {
      controlsHidden: false,
      onlyOut: false,
      selected: 0,
      get tableClass() {
        return this.onlyOut ? 'only-out' : '';
      },
      get onlyOutLabel() {
        return this.onlyOut ? 'Show all books' : 'Only out of stock';
      },
      toggleOnlyOut: function () {
        this.onlyOut = !this.onlyOut;
      },
      recount: function () {
        this.selected = this.$root.querySelectorAll('input[data-stock-select]:checked').length;
      }
    };
  });
});
