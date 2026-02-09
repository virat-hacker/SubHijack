package banner

import (
	"fmt"
)

// prints the version message
const version = "v0.0.1"

func PrintVersion() {
	fmt.Printf("Current subhijack version %s\n", version)
}

// Prints the Colorful banner
func PrintBanner() {
	banner := `
                 __     __     _    _               __  
   _____ __  __ / /_   / /_   (_)  (_)____ _ _____ / /__
  / ___// / / // __ \ / __ \ / /  / // __  // ___// //_/
 (__  )/ /_/ // /_/ // / / // /  / // /_/ // /__ / ,<   
/____/ \__,_//_.___//_/ /_//_/__/ / \__,_/ \___//_/|_|  
                             /___/
`
	fmt.Printf("%s\n%60s\n\n", banner, "Current subhijack version "+version)
}
